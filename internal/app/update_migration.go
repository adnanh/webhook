package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/xtulnx/webhook/internal/network"
	yaml "gopkg.in/yaml.v2"
)

// Type changes never rewrite deployment files. The caller supplies the actual
// config and working directory that will be used after restarting the service.
func validateUpdateMigration(config, directory, kind string) error {
	if config == "" || directory == "" {
		return errors.New("跨类型变更需要 --migration-config 和 --working-directory")
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return errors.New("迁移工作目录不可用")
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		return errors.New("迁移总配置不可读")
	}
	var cfg map[string]interface{}
	if err := yaml.UnmarshalStrict(raw, &cfg); err != nil {
		return errors.New("迁移总配置解析失败")
	}
	if err := validateMigrationFlags(cfg); err != nil {
		return err
	}
	var nc *network.Config
	embedded, hasEmbedded := cfg["network"]
	external, hasExternal := cfg["network-config"]
	if hasEmbedded && hasExternal {
		return errors.New("迁移配置不能同时指定 network 和 network-config")
	}
	if hasEmbedded {
		data, e := yaml.Marshal(embedded)
		if e != nil {
			return errors.New("迁移组网配置解析失败")
		}
		nc, err = network.ParseConfig(data, filepath.Dir(config))
	} else if hasExternal {
		path, ok := external.(string)
		if !ok || path == "" {
			return errors.New("迁移 network-config 必须是路径")
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(config), path)
		}
		nc, err = network.LoadConfig(path)
	}
	if err != nil {
		return errors.New("迁移组网配置无效，请检查角色和凭据")
	}
	_, err = readLocalHooks(localHookOptions{Config: config, Directory: directory})
	if err != nil {
		return err
	}
	switch kind {
	case "webhook":
		if nc != nil {
			return errors.New("纯 webhook 构建不支持组网配置")
		}
	case "hub":
		if nc == nil || nc.Mode != "hub" || hasMigrationHooks(cfg) {
			return errors.New("hub 构建需要纯 hub 配置且不能加载本地 Hook 来源")
		}
	case "agent":
		if nc == nil || nc.Mode != "agent" {
			return errors.New("agent 构建需要 agent 配置，不能包含 Hub 或 both 模式")
		}
		if !nc.Agent.WithWebhook && (hasMigrationHooks(cfg) || cfg["admin"] == true) {
			return errors.New("未启用本地 Webhook 的 agent 不能加载 Hook 来源或启用 Admin")
		}
	case "full":
	default:
		return errors.New("未知迁移构建类型")
	}
	return nil
}

func hasMigrationHooks(cfg map[string]interface{}) bool {
	for _, key := range []string{"hooks", "hooks-dir"} {
		switch v := cfg[key].(type) {
		case string:
			if v != "" {
				return true
			}
		case []interface{}:
			if len(v) != 0 {
				return true
			}
		}
	}
	return false
}

// Use detached flag values: validating a migration must not alter this process's
// configuration or echo values that may contain credentials.
func validateMigrationFlags(cfg map[string]interface{}) error {
	fs := flag.NewFlagSet("migration", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	flag.CommandLine.VisitAll(func(f *flag.Flag) {
		g, ok := f.Value.(flag.Getter)
		if !ok {
			return
		}
		switch g.Get().(type) {
		case bool:
			fs.Bool(f.Name, false, "")
		case int:
			fs.Int(f.Name, 0, "")
		case int64:
			fs.Int64(f.Name, 0, "")
		case time.Duration:
			fs.Duration(f.Name, 0, "")
		case string:
			fs.String(f.Name, "", "")
		}
	})
	for _, key := range []string{"hooks", "hooks-dir", "header", "socket"} {
		if fs.Lookup(key) == nil {
			fs.String(key, "", "")
		}
	}
	if runtime.GOOS != "windows" {
		for _, key := range []string{"setuid", "setgid"} {
			if fs.Lookup(key) == nil {
				fs.Int(key, 0, "")
			}
		}
	}
	for key, value := range cfg {
		if key == "network" {
			continue
		}
		if fs.Lookup(key) == nil {
			return fmt.Errorf("未知迁移总配置选项 %q", key)
		}
		values, list := value.([]interface{})
		if !list {
			values = []interface{}{value}
		} else if key != "hooks" && key != "hooks-dir" && key != "header" {
			return fmt.Errorf("迁移配置选项 %q 不接受列表", key)
		}
		for _, v := range values {
			if err := fs.Set(key, fmt.Sprint(v)); err != nil {
				return fmt.Errorf("迁移配置选项 %q 的值无效", key)
			}
		}
	}
	for _, key := range []string{"version", "build-info", "list-cipher-suites"} {
		if fs.Lookup(key).Value.(flag.Getter).Get() == true {
			return fmt.Errorf("迁移服务配置不能启用 %q", key)
		}
	}
	return nil
}

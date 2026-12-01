package app

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func validateUpdateMigrationContext(config, directory, kind, argsFile string) error {
	if err := validateUpdateServiceArgs(config, directory, argsFile); err != nil {
		return err
	}
	return validateUpdateMigration(config, directory, kind)
}

// Validate the operator-supplied argv, never a shell command string. Only the
// managed service's config and shutdown budget are accepted as CLI overrides;
// all other settings must be consolidated into the migration config first.
// This does not claim to discover or rewrite external service-manager state.
func validateUpdateServiceArgs(config, directory, argsFile string) error {
	if argsFile == "" {
		return errors.New("跨类型变更需要 --service-args 指定实际服务启动参数的 JSON 数组文件")
	}
	f, err := os.Open(argsFile)
	if err != nil {
		return errors.New("服务启动参数文件不可读")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return errors.New("服务启动参数文件必须是至多 64 KiB 的普通文件")
	}
	var args []string
	decoder := json.NewDecoder(io.LimitReader(f, 65537))
	if err := decoder.Decode(&args); err != nil || args == nil {
		return errors.New("服务启动参数必须是 JSON 字符串数组")
	}
	// Reject trailing data as well as a second JSON value.
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("服务启动参数包含多余内容")
	}
	var configArg string
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch name {
		case "-c", "-config", "--config", "-shutdown-timeout", "--shutdown-timeout":
		default:
			return errors.New("服务存在额外启动参数；请先将覆盖项移入迁移总配置，仅保留配置路径和 shutdown-timeout")
		}
		if !inline {
			i++
			if i >= len(args) {
				return errors.New("服务启动参数缺少值")
			}
			value = args[i]
		}
		if strings.Contains(name, "shutdown-timeout") {
			duration, err := time.ParseDuration(value)
			if err != nil || duration < 0 {
				return errors.New("服务 shutdown-timeout 无效")
			}
		} else {
			if configArg != "" || value == "" {
				return errors.New("服务必须且只能指定一次总配置路径")
			}
			configArg = value
		}
	}
	if configArg == "" || config == "" || directory == "" {
		return errors.New("服务启动参数必须指定迁移总配置，并提供实际工作目录")
	}
	if !filepath.IsAbs(configArg) {
		configArg = filepath.Join(directory, configArg)
	}
	want, e1 := os.Stat(config)
	got, e2 := os.Stat(configArg)
	if e1 != nil || e2 != nil || !os.SameFile(want, got) {
		return errors.New("服务启动配置与迁移总配置不一致或不可读")
	}
	return nil
}

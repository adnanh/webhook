package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ghodss/yaml"
	"github.com/xtulnx/webhook/internal/buildinfo"
	"github.com/xtulnx/webhook/internal/hook"
)

// Management commands load their own configuration and never initialize the server.
type localHookOptions struct {
	Config     string
	File       string
	Directory  string
	Template   bool
	JSON       bool
	Secrets    bool
	ID         string
	TargetType string
}

type localHookFile struct {
	Path  string     `json:"path"`
	Hooks hook.Hooks `json:"hooks"`
}

// Migration inspection uses the target's configuration capabilities, independent
// of the updater's build. It validates files without starting runtime services.
func readLocalHookSources(o localHookOptions, enforceBuild bool) ([]localHookFile, error) {
	if enforceBuild {
		o.TargetType = buildinfo.BinaryType
	}
	base, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if o.Directory != "" {
		base, err = filepath.Abs(o.Directory)
		if err != nil {
			return nil, err
		}
		info, e := os.Stat(base)
		if e != nil {
			return nil, e
		}
		if !info.IsDir() {
			return nil, errors.New("working-directory 必须是目录")
		}
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(base, p)
	}
	paths := []string{}
	dirs := []string{}
	template := o.Template
	if o.Config != "" {
		// The config argument itself is relative to the CLI directory, as in server startup.
		data, e := os.ReadFile(o.Config)
		if e != nil {
			return nil, e
		}
		var cfg map[string]interface{}
		if e = yaml.Unmarshal(data, &cfg); e != nil {
			return nil, fmt.Errorf("总配置解析失败: %w", e)
		}
		if enforceBuild {
			if err := validateBuildConfigFields(cfg); err != nil {
				return nil, err
			}
		}
		schema := newServiceConfigSchema()
		for key := range cfg {
			if schema.Lookup(key) == nil && key != "network" {
				return nil, fmt.Errorf("未知总配置选项 %q", key)
			}
		}
		if _, _, err := configuredCommandIdentity(cfg); err != nil {
			return nil, err
		}
		extract := func(key string) ([]string, error) {
			v, ok := cfg[key]
			if !ok {
				return nil, nil
			}
			if s, ok := v.(string); ok {
				return []string{s}, nil
			}
			list, ok := v.([]interface{})
			if !ok {
				return nil, fmt.Errorf("%s 必须是路径或路径列表", key)
			}
			out := []string{}
			for _, v := range list {
				s, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("%s 包含非字符串路径", key)
				}
				out = append(out, s)
			}
			return out, nil
		}
		paths, err = extract("hooks")
		if err != nil {
			return nil, err
		}
		dirs, err = extract("hooks-dir")
		if err != nil {
			return nil, err
		}
		if enforceBuild && o.TargetType == buildinfo.TypeAgent {
			nc, err := inspectAgentGlobalConfig(cfg, o.Config)
			if err != nil {
				return nil, errors.New("Agent 组网配置校验失败，请检查角色、字段与凭据")
			}
			if err := validateAgentHookFields(cfg, nc.usesLocalHooks); err != nil {
				return nil, err
			}
		}
		if v, ok := cfg["template"]; ok {
			b, ok := v.(bool)
			if !ok {
				return nil, errors.New("template 必须是布尔值")
			}
			template = template || b
		}
		if len(paths) == 0 && len(dirs) == 0 {
			var nc *roleConfigInspection
			embedded, hasEmbedded := cfg["network"]
			external, hasExternal := cfg["network-config"]
			if hasEmbedded && hasExternal {
				return nil, errors.New("不能同时指定 network 与 network-config")
			}
			if hasEmbedded {
				raw, e := yaml.Marshal(embedded)
				if e != nil {
					return nil, errors.New("无效的内联组网配置")
				}
				nc, err = inspectTargetRoleConfig(raw, filepath.Dir(o.Config), o.TargetType)
			} else if hasExternal {
				name, ok := external.(string)
				if !ok || name == "" {
					return nil, errors.New("network-config 必须是路径")
				}
				if !filepath.IsAbs(name) {
					name = filepath.Join(filepath.Dir(o.Config), name)
				}
				nc, err = inspectTargetRoleConfigFile(name, o.TargetType)
			}
			if err != nil {
				return nil, errors.New("组网配置校验失败，请检查来源、字段与凭据")
			}
			if nc != nil && !nc.usesLocalHooks {
				return []localHookFile{}, nil
			}
		}
	} else if o.File != "" {
		paths = append(paths, o.File)
	}
	if len(paths) == 0 && len(dirs) == 0 {
		paths = append(paths, "hooks.json")
	}
	failures := []error{}
	for _, d := range dirs {
		found, e := directoryHooksFiles(resolve(d))
		if e != nil {
			failures = append(failures, e)
		} else {
			paths = append(paths, found...)
		}
	}
	seen := map[string]bool{}
	ids := map[string]string{}
	out := []localHookFile{}
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			failures = append(failures, errors.New("Hook 路径不能为空"))
			continue
		}
		p = resolve(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		info, e := os.Stat(p)
		if e != nil {
			failures = append(failures, fmt.Errorf("%s: %w", p, e))
			continue
		}
		if !info.Mode().IsRegular() {
			failures = append(failures, fmt.Errorf("%s 不是普通文件", p))
			continue
		}
		hs, e := loadHookFile(p, template, true)
		if e != nil {
			failures = append(failures, e)
			continue
		}
		for _, h := range hs {
			id := strings.TrimSpace(h.ID)
			if id == "" {
				failures = append(failures, fmt.Errorf("%s: Hook ID 不能为空", p))
			}
			if prev, ok := ids[id]; ok {
				failures = append(failures, fmt.Errorf("Hook %q 重复定义于 %s 和 %s", h.ID, prev, p))
			}
			ids[id] = p
		}
		out = append(out, localHookFile{p, hs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, errors.Join(failures...)
}

func configuredCommandIdentity(cfg map[string]interface{}) (string, string, error) {
	values := [2]string{}
	for i, key := range []string{"command-user", "command-group"} {
		if value, exists := cfg[key]; exists {
			switch v := value.(type) {
			case string:
				values[i] = v
			case int, int64, uint64, float64:
				values[i] = fmt.Sprint(v)
				if number, ok := v.(float64); ok {
					values[i] = strconv.FormatFloat(number, 'f', -1, 64)
				}
				if _, err := strconv.ParseUint(values[i], 10, 32); err != nil {
					return "", "", fmt.Errorf("%s 必须是账号名称或非负数字 ID", key)
				}
			default:
				return "", "", fmt.Errorf("%s 必须是账号名称或非负数字 ID", key)
			}
		}
	}
	return values[0], values[1], hook.ValidateCommandIdentity(values[0], values[1])
}

// Both runtime strict loading and local management use the same parser and
// diagnostics. Parser/template errors may contain expanded secrets; report the
// source and category rather than the raw error in strict mode.
func loadHookFile(path string, asTemplate, strict bool) (hook.Hooks, error) {
	var hs hook.Hooks
	var err error
	if strict {
		err = hs.LoadFromFileStrict(path, asTemplate)
	} else {
		err = hs.LoadFromFile(path, asTemplate)
	}
	if err != nil && strict {
		return nil, fmt.Errorf("%s: 配置解析失败", path)
	}
	return hs, err
}

func isHooksConfigFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".yaml", ".yml":
		return true
	default:
		return false
	}
}

func directoryHooksFiles(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("cannot read hooks directory %q: %w", directory, err)
	}

	resolvedDirectory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve hooks directory %q: %w", directory, err)
	}

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !isHooksConfigFile(entry.Name()) {
			continue
		}

		path := filepath.Join(directory, entry.Name())
		resolvedPath, err := filepath.EvalSymlinks(path)
		if err != nil {
			log.Printf("ignoring hooks file %s: %v", path, err)
			continue
		}
		relative, err := filepath.Rel(resolvedDirectory, resolvedPath)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
			log.Printf("ignoring hooks file %s because it resolves outside its configured directory", path)
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			log.Printf("ignoring hooks file %s because it is not a regular file", path)
			continue
		}
		files = append(files, path)
	}

	sort.Strings(files)
	return files, nil
}

func readLocalHooks(o localHookOptions) ([]localHookFile, error) {
	return readLocalHookSources(o, true)
}

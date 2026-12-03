package app

import "fmt"

// Both hub startup and cross-type migration must reject the same unsupported
// fields, including explicitly empty/false values.
func validateHubConfigFields(cfg map[string]interface{}) error {
	for _, name := range []string{"hooks", "hooks-dir", "runtime-dir", "template", "hotreload", "nopanic", "strict-hook-validation", "urlprefix", "http-methods", "max-multipart-mem", "command-timeout", "command-inherit-environment", "command-user", "command-group", "command-output-limit", "max-concurrency", "max-total-concurrency"} {
		if _, exists := cfg[name]; exists {
			return fmt.Errorf("hub 构建不支持 %s 配置", name)
		}
	}
	return nil
}

func validateAgentConfigFields(cfg map[string]interface{}) error {
	for name := range cfg {
		if name == "admin" || len(name) > 6 && name[:6] == "admin-" {
			return fmt.Errorf("agent 构建不支持 %s 配置", name)
		}
		switch name {
		case "ip", "port", "socket", "secure", "cert", "key", "tls-min-version", "cipher-suites", "status-path", "list-cipher-suites", "setuid", "setgid", "update-enabled", "update-repository", "update-state-dir":
			return fmt.Errorf("agent 构建不支持 %s 配置", name)
		}
	}
	return nil
}

func validateAgentHookFields(cfg map[string]interface{}, enabled bool) error {
	if enabled {
		return nil
	}
	for _, name := range []string{"hooks", "hooks-dir", "runtime-dir", "template", "hotreload", "nopanic", "strict-hook-validation", "urlprefix", "http-methods", "max-multipart-mem", "max-body-size", "read-body-timeout", "command-timeout", "command-inherit-environment", "command-user", "command-group", "command-output-limit", "max-concurrency", "max-total-concurrency", "header"} {
		if _, exists := cfg[name]; exists {
			return fmt.Errorf("未启用 with_webhook 的 Agent 不支持 %s 配置", name)
		}
	}
	return nil
}

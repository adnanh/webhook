package app

import "fmt"

// Both hub startup and cross-type migration must reject the same unsupported
// fields, including explicitly empty/false values.
func validateHubConfigFields(cfg map[string]interface{}) error {
	for _, name := range []string{"hooks", "hooks-dir", "runtime-dir", "template", "hotreload", "nopanic", "strict-hook-validation", "urlprefix", "http-methods", "max-multipart-mem", "command-timeout", "command-output-limit", "max-concurrency", "max-total-concurrency"} {
		if _, exists := cfg[name]; exists {
			return fmt.Errorf("hub 构建不支持 %s 配置", name)
		}
	}
	return nil
}

package app

import (
	"fmt"
	"github.com/xtulnx/webhook/internal/networkconfig"
	"gopkg.in/yaml.v2"
	"path/filepath"
)

// These adapters validate configuration without constructing a Hub, starting
// an Agent, opening listeners, or preparing in-process Webhook services.
func inspectRoleConfig(data []byte, base string) (*roleConfigInspection, error) {
	cfg, err := networkconfig.ParseConfig(data, base)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}

func inspectRoleConfigFile(path string) (*roleConfigInspection, error) {
	cfg, err := networkconfig.LoadConfig(path)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}

func inspectTargetRoleConfig(data []byte, base, kind string) (*roleConfigInspection, error) {
	if kind != "agent" {
		return inspectRoleConfig(data, base)
	}
	cfg, err := networkconfig.ParseAgentBuildConfig(data, base)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}
func inspectTargetRoleConfigFile(path, kind string) (*roleConfigInspection, error) {
	if kind != "agent" {
		return inspectRoleConfigFile(path)
	}
	cfg, err := networkconfig.LoadAgentBuildConfig(path)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}

func inspectAgentGlobalConfig(cfg map[string]interface{}, path string) (*roleConfigInspection, error) {
	embedded, inline := cfg["network"]
	external, file := cfg["network-config"]
	if inline == file {
		return nil, fmt.Errorf("agent 总配置必须且只能指定 network 或 network-config")
	}
	if inline {
		raw, err := yaml.Marshal(embedded)
		if err != nil {
			return nil, err
		}
		return inspectTargetRoleConfig(raw, filepath.Dir(path), "agent")
	}
	name, ok := external.(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("network-config 必须是路径")
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(filepath.Dir(path), name)
	}
	return inspectTargetRoleConfigFile(name, "agent")
}

func summarizeRoleConfig(cfg *networkconfig.Config) *roleConfigInspection {
	return &roleConfigInspection{mode: cfg.Mode, usesLocalHooks: cfg.Agent != nil && cfg.Agent.WithWebhook}
}

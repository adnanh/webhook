package networkconfig

import (
	"errors"
	"gopkg.in/yaml.v2"
	"os"
	"path/filepath"
)

// The dedicated Agent defaults to preconfigured Hooks served through the Hub.
// full keeps its historical defaults. Validate before rewriting so duplicate
// and unknown fields remain errors in both paths.
func ParseAgentBuildConfig(data []byte, base string) (*Config, error) {
	var root map[string]interface{}
	if err := yaml.UnmarshalStrict(data, &root); err != nil {
		return nil, err
	}
	if root["mode"] != "agent" {
		return nil, errors.New("agent 构建需要纯 agent 组网配置")
	}
	if agent, ok := root["agent"].(map[interface{}]interface{}); ok {
		if _, exists := agent["with_webhook"]; !exists {
			agent["with_webhook"] = true
		}
		if _, exists := agent["webhook_only_via_hub"]; !exists {
			agent["webhook_only_via_hub"] = agent["with_webhook"]
		}
	}
	raw, err := yaml.Marshal(root)
	if err != nil {
		return nil, err
	}
	cfg, err := ParseConfig(raw, base)
	if err != nil {
		return nil, err
	}
	if cfg.Hub != nil || cfg.Agent == nil {
		return nil, errors.New("agent 构建不能装配 Hub")
	}
	if cfg.Agent.WithWebhook && !cfg.Agent.WebhookOnlyViaHub {
		return nil, errors.New("agent 构建的 Hook 仅通过 Hub 接入；本地监听请使用 full")
	}
	return cfg, nil
}
func LoadAgentBuildConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseAgentBuildConfig(raw, filepath.Dir(path))
}

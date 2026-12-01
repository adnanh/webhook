package app

import "github.com/xtulnx/webhook/internal/networkconfig"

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

func summarizeRoleConfig(cfg *networkconfig.Config) *roleConfigInspection {
	return &roleConfigInspection{mode: cfg.Mode, usesLocalHooks: cfg.Agent != nil && cfg.Agent.WithWebhook}
}

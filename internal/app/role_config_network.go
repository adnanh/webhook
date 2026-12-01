package app

import "github.com/xtulnx/webhook/internal/network"

// These adapters validate configuration without constructing a Hub, starting
// an Agent, opening listeners, or preparing in-process Webhook services.
func inspectRoleConfig(data []byte, base string) (*roleConfigInspection, error) {
	cfg, err := network.ParseConfig(data, base)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}

func inspectRoleConfigFile(path string) (*roleConfigInspection, error) {
	cfg, err := network.LoadConfig(path)
	if err != nil {
		return nil, err
	}
	return summarizeRoleConfig(cfg), nil
}

func summarizeRoleConfig(cfg *network.Config) *roleConfigInspection {
	return &roleConfigInspection{mode: cfg.Mode, usesLocalHooks: cfg.Agent != nil && cfg.Agent.WithWebhook}
}

package network

import (
	"testing"

	"github.com/xtulnx/webhook/internal/networkconfig"
)

func validatedHubConfig(t *testing.T, cfg *HubConfig) *HubConfig {
	t.Helper()
	if err := networkconfig.ValidateHub(cfg, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func validatedAgentConfig(t *testing.T, cfg *AgentConfig) *AgentConfig {
	t.Helper()
	if err := ValidateAgent(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

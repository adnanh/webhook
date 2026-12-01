package networkconfig

import (
	"strings"
	"testing"
)

func TestAgentBuildDefaultsAndBoundaries(t *testing.T) {
	base := "mode: agent\nagent:\n  id: node\n  server: ws://127.0.0.1:9000\n  token: " + strings.Repeat("a", 32) + "\n"
	for _, tc := range []struct {
		extra        string
		valid, local bool
	}{
		{"", true, true},
		{"  with_webhook: false\n", true, false},
		{"  webhook_only_via_hub: false\n", false, false},
		{"  with_webhook: false\n  webhook_only_via_hub: true\n", false, false},
		{"  unknown: true\n", false, false},
		{"  id: duplicate\n", false, false},
	} {
		cfg, err := ParseAgentBuildConfig([]byte(base+tc.extra), t.TempDir())
		if (err == nil) != tc.valid {
			t.Fatalf("%q valid=%v error=%v", tc.extra, tc.valid, err)
		}
		if err == nil && (cfg.Agent.WithWebhook != tc.local || cfg.Agent.WebhookOnlyViaHub != tc.local) {
			t.Fatalf("defaults=%+v", cfg.Agent)
		}
	}
	full, err := ParseConfig([]byte(base), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if full.Agent.WithWebhook || full.Agent.WebhookOnlyViaHub {
		t.Fatal("full defaults changed")
	}
	for _, mode := range []string{"hub", "both"} {
		if _, err := ParseAgentBuildConfig([]byte(strings.Replace(base, "mode: agent", "mode: "+mode, 1)), t.TempDir()); err == nil {
			t.Fatalf("accepted %s", mode)
		}
	}
}

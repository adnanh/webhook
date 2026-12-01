package networkconfig

import (
	"strings"
	"testing"
)

func TestAgentServerBaseURL(t *testing.T) {
	for _, test := range []struct {
		server, want string
	}{
		{"wss://hub.example.com", "wss://hub.example.com"},
		{"wss://hub.example.com/", "wss://hub.example.com"},
		{"wss://hub.example.com/wh1", "wss://hub.example.com/wh1"},
		{"wss://hub.example.com/wh1/", "wss://hub.example.com/wh1"},
		{"wss://hub.example.com/team/wh1/", "wss://hub.example.com/team/wh1"},
		{"wss://hub.example.com/custom-hub/", "wss://hub.example.com/custom-hub"},
		{"wss://hub.example.com/teams/project-a/hub/", "wss://hub.example.com/teams/project-a/hub"},
		{"ws://127.0.0.1:19001/wh1/", "ws://127.0.0.1:19001/wh1"},
		{"ws://hub.example.com/wh1/", ""},
		{"https://hub.example.com/wh1/", ""},
		{"/wh1/", ""},
		{"wss://user:pass@hub.example.com/wh1/", ""},
		{"wss://hub.example.com/wh1/?key=value", ""},
		{"wss://hub.example.com/wh1/?", ""},
		{"wss://hub.example.com/wh1/#fragment", ""},
		{"wss://hub.example.com/wh1/#", ""},
		{"wss://hub.example.com/%zz", ""},
	} {
		t.Run(test.server, func(t *testing.T) {
			cfg := &AgentConfig{Server: test.server, ID: "node", Token: strings.Repeat("x", 64)}
			err := ValidateAgent(cfg)
			if test.want == "" {
				if err == nil {
					t.Fatal("invalid server accepted")
				}
				return
			}
			if err != nil || cfg.Server != test.want {
				t.Fatalf("server = %q, error = %v; want %q", cfg.Server, err, test.want)
			}
		})
	}
}

func TestAgentAllowInsecureWS(t *testing.T) {
	for _, test := range []struct {
		server         string
		defaultAllowed bool
		optInAllowed   bool
	}{
		{"ws://host.docker.internal:9000/", false, true},
		{"ws://172.17.0.1:9000", false, true},
		{"ws://hub.example.com:9000/team/", false, true},
		{"ws://[fd00::1]:9000", false, true},
		{"ws://127.0.0.1:9000", true, true},
		{"ws://localhost:9000", true, true},
		{"ws://[::1]:9000", true, true},
		{"wss://hub.example.com", true, true},
		{"https://hub.example.com", false, false},
		{"ws://user:pass@hub.example.com", false, false},
		{"ws://hub.example.com?token=value", false, false},
		{"ws://hub.example.com#fragment", false, false},
	} {
		t.Run(test.server, func(t *testing.T) {
			for _, allow := range []bool{false, true} {
				cfg := &AgentConfig{Server: test.server, ID: "node", Token: strings.Repeat("x", 64), AllowInsecureWS: allow}
				err := ValidateAgent(cfg)
				want := test.defaultAllowed
				if allow {
					want = test.optInAllowed
				}
				if (err == nil) != want {
					t.Fatalf("allow=%v: ValidateAgent() = %v, want valid=%v", allow, err, want)
				}
			}
		})
	}
}

func TestParseAgentAllowInsecureWS(t *testing.T) {
	for _, allow := range []string{"false", "true"} {
		cfg, err := ParseConfig([]byte("mode: agent\nagent:\n  server: ws://host.docker.internal:9000\n  id: node\n  token: "+strings.Repeat("x", 64)+"\n  allow_insecure_ws: "+allow+"\n"), t.TempDir())
		if allow == "false" {
			if err == nil {
				t.Fatal("non-loopback WS accepted without opt-in")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.Agent.AllowInsecureWS {
			t.Fatal("allow_insecure_ws was not preserved")
		}
	}
}

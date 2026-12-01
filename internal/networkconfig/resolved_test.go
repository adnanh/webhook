package networkconfig

import (
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestResolvedConfiguration(t *testing.T) {
	dir := t.TempDir()
	secret := strings.Repeat("k", 64)
	if err := os.WriteFile(filepath.Join(dir, "node.token"), []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const hubYAML = `mode: hub
hub:
  nodes:
    - {id: node, token_file: node.token, services: [webhook]}
  hook_routes:
    - {path: /deploy, hook: deploy, agents: ["*"], allow_ips: [192.0.2.0/24, "::1"]}
`
	configPath := filepath.Join(dir, "hub.yaml")
	if err := os.WriteFile(configPath, []byte(hubYAML), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(secret))
	if cfg.Hub.Nodes[0].AuthenticationKey() != key {
		t.Fatal("relative token_file did not resolve the Hub authentication key")
	}
	route := cfg.Hub.Routes[0]
	if !reflect.DeepEqual(route.TargetNodes(), []string{"node"}) {
		t.Fatalf("resolved targets = %v", route.TargetNodes())
	}
	targets := route.TargetNodes()
	targets[0] = "changed"
	if route.TargetNodes()[0] != "node" {
		t.Fatal("target snapshot mutates validated configuration")
	}
	for _, test := range []struct {
		ip   string
		want bool
	}{{"192.0.2.1", true}, {"::1", true}, {"198.51.100.1", false}, {"invalid", false}} {
		if got := route.AllowsIP(net.ParseIP(test.ip)); got != test.want {
			t.Errorf("AllowsIP(%q) = %v, want %v", test.ip, got, test.want)
		}
	}
	denied, err := ParseConfig([]byte(strings.Replace(hubYAML, "allow_ips: [192.0.2.0/24, \"::1\"]", "deny_ips: [192.0.2.0/24]", 1)), dir)
	if err != nil {
		t.Fatal(err)
	}
	if denied.Hub.Routes[0].AllowsIP(net.ParseIP("192.0.2.1")) || !denied.Hub.Routes[0].AllowsIP(net.ParseIP("198.51.100.1")) {
		t.Fatal("resolved deny policy changed")
	}
	agent, err := ParseConfig([]byte("mode: agent\nagent:\n  id: node\n  server: wss://hub.example.test\n  token_file: node.token\n  ca_file: ca.pem\n  with_webhook: true\n  webhook_only_via_hub: true\n"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Agent.AuthenticationKey() != key || agent.Agent.CAFile != filepath.Join(dir, "ca.pem") || len(agent.Agent.Services) != 1 || agent.Agent.Services[0].Name != "webhook" {
		t.Fatal("resolved Agent credential, CA path, or in-process service changed")
	}
	// Private derived fields cannot bypass strict YAML validation.
	for _, extra := range []string{"  tokenHash: injected\n", "  token: duplicate\n"} {
		if _, err := ParseConfig([]byte("mode: agent\nagent:\n  id: node\n  server: ws://127.0.0.1:9000\n  token_file: node.token\n"+extra), dir); err == nil {
			t.Fatal("invalid credentials or derived field accepted")
		}
	}
}

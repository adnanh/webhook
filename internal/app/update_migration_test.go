package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateMigrationConfiguration(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("hooks.json", "[]")
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBHOOK_MIGRATION_TEST_TOKEN", "migration-fixture-token-0123456789")
	t.Setenv("WEBHOOK_MIGRATION_MISSING_TOKEN", "")
	hub := "network:\n  mode: hub\n  hub:\n    nodes:\n      - id: node\n        token_env: WEBHOOK_MIGRATION_TEST_TOKEN\n        services: [webhook]\n"
	agent := "network:\n  mode: agent\n  agent:\n    server: ws://127.0.0.1:9000\n    id: node\n    token_env: WEBHOOK_MIGRATION_TEST_TOKEN\n"
	write("network.yaml", strings.TrimPrefix(hub, "network:\n"))
	for _, tc := range []struct {
		name, kind, config string
		valid              bool
	}{
		{"webhook", "webhook", "hooks: hooks.json\n", true},
		{"hub", "hub", hub, true},
		{"external-hub", "hub", "network-config: network.yaml\n", true},
		{"agent", "agent", agent, true},
		{"agent-webhook", "agent", agent + "    with_webhook: true\nhooks: hooks.json\n", true},
		{"agent-only-via-hub", "agent", agent + "    with_webhook: true\n    webhook_only_via_hub: true\nhooks: hooks.json\n", true},
		{"agent-missing-token", "agent", strings.ReplaceAll(agent, "WEBHOOK_MIGRATION_TEST_TOKEN", "WEBHOOK_MIGRATION_MISSING_TOKEN"), false},
		{"full", "full", hub, true},
		{"webhook-network", "webhook", hub, false},
		{"hub-local-hooks", "hub", hub + "hooks: hooks.json\n", false},
		{"hub-empty-hooks-field", "hub", hub + "hooks: []\n", false},
		{"hub-execution-field", "hub", hub + "command-timeout: 1s\n", false},
		{"hub-disabled-reload-field", "hub", hub + "hotreload: false\n", false},
		{"hub-empty-directory", "hub", hub + "hooks-dir: empty\n", false},
		{"hub-needs-network", "hub", "hooks: hooks.json\n", false},
		{"agent-hub", "agent", hub, false},
		{"agent-ignored-hooks", "agent", agent + "    with_webhook: false\nhooks: hooks.json\n", false},
		{"agent-disabled-empty-hooks", "agent", agent + "    with_webhook: false\nhooks: []\n", false},
		{"agent-disabled-runtime", "agent", agent + "    with_webhook: false\nruntime-dir: ''\n", false},
		{"agent-ignored-admin", "agent", agent + "admin: true\n", false},
		{"bad-value", "hub", hub + "port: sensitive-invalid-value\n", false},
		{"bad-list", "hub", hub + "port: [9000]\n", false},
		{"unknown", "hub", hub + "unknown: sensitive-invalid-value\n", false},
		{"duplicate", "hub", hub + "port: 9000\nport: 9001\n", false},
		{"exit-query", "hub", hub + "version: true\n", false},
		{"both-sources", "hub", hub + "network-config: network.yaml\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := *port
			err := validateUpdateMigration(write(tc.name+".yaml", tc.config), dir, tc.kind)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if *port != before || err != nil && strings.Contains(err.Error(), "sensitive-invalid-value") {
				t.Fatal("migration validation changed configuration or exposed a value")
			}
		})
	}
	if err := validateUpdateMigration("", dir, "hub"); err == nil {
		t.Fatal("missing config accepted")
	}
	if err := validateUpdateMigration(filepath.Join(dir, "hub.yaml"), "", "hub"); err == nil {
		t.Fatal("missing working directory accepted")
	}
}

func TestUpdateTypeFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--type", "unknown"},
		{"--force-type-change"},
		{"--migration-config", "ignored.yaml"},
		{"--working-directory", "."},
		{"--service-args", "ignored.json"},
	} {
		var out, errs bytes.Buffer
		if code := runUpdateApply(args, strings.NewReader(""), &out, &errs); code != 2 {
			t.Fatalf("args=%v code=%d stderr=%s", args, code, &errs)
		}
	}
}

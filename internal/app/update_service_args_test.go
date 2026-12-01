package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationServiceArguments(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "service.yaml")
	if err := os.WriteFile(config, []byte("port: 9000\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		args  []string
		valid bool
	}{
		{"managed", []string{"-c", config, "-shutdown-timeout", "30s"}, true},
		{"relative", []string{"--config=service.yaml"}, true},
		{"no-config", []string{}, false},
		{"wrong-config", []string{"-c", "other.yaml"}, false},
		{"duplicate-config", []string{"-c", config, "--config=" + config}, false},
		{"hook-override", []string{"-c", config, "-hooks", "sensitive-value"}, false},
		{"network-override", []string{"-c", config, "-network-config", "sensitive-value"}, false},
		{"query", []string{"-c", config, "-build-info"}, false},
		{"command", []string{"update", "apply"}, false},
		{"missing-value", []string{"-c"}, false},
		{"negative-budget", []string{"-c", config, "-shutdown-timeout=-1s"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.args)
			path := filepath.Join(dir, "argv.json")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			err := validateUpdateServiceArgs(config, dir, path)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if err != nil && strings.Contains(err.Error(), "sensitive-value") {
				t.Fatal("argument leaked")
			}
		})
	}
	path := filepath.Join(dir, "bad.json")
	for _, raw := range []string{"null", "{}", "[1]", "[] []", strings.Repeat(" ", 65537)} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := validateUpdateServiceArgs(config, dir, path); err == nil {
			t.Fatal("invalid argv accepted")
		}
	}
	if err := validateUpdateServiceArgs(config, dir, ""); err == nil {
		t.Fatal("missing argv accepted")
	}
}

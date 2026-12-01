//go:build !hub && !agent

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
	"github.com/xtulnx/webhook/internal/hook"
)

func buildPureWebhook(t *testing.T, entry string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "webhook")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-tags", "webhook", "-ldflags=-X main.version=9.8.7", "-o", binary, entry)
	cmd.Dir = "../.."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build webhook: %v\n%s", err, output)
	}
	return binary
}

func runBuildCommand(t *testing.T, binary string, success bool, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = t.TempDir()
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil || (err == nil) != success {
		t.Fatalf("args=%v: error=%v timeout=%v\n%s", args, err, ctx.Err(), output)
	}
	return string(output)
}

func TestPureWebhookBuild(t *testing.T) {
	for _, entry := range []string{".", "./cmd/webhook"} {
		t.Run(entry, func(t *testing.T) {
			binary := buildPureWebhook(t, entry)
			var info buildinfo.Info
			if err := json.Unmarshal([]byte(runBuildCommand(t, binary, true, "-build-info")), &info); err != nil {
				t.Fatal(err)
			}
			if info.BinaryType != "webhook" || info.Version != "9.8.7" || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
				t.Fatalf("wrong build identity: %+v", info)
			}
			for _, args := range [][]string{{"--help"}, {"config", "--help"}, {"config", "init", "--help"}, {"config", "template", "--help"}, {"config", "template", "list", "--json"}, {"config", "template", "global", "admin", "tls"}} {
				output := runBuildCommand(t, binary, true, args...)
				for _, unsupported := range []string{"network-config", "network-hub", "network-agent", "network-both", "Hub/Agent", "webhook agent", "global|hub", "global/hub"} {
					if strings.Contains(output, unsupported) {
						t.Errorf("args=%v advertises %q", args, unsupported)
					}
				}
			}
			for _, args := range [][]string{
				{"agent", "--help"}, {"-network-config", "unused.yaml"},
				{"config", "template", "hub"}, {"config", "template", "agent"}, {"config", "template", "both"},
				{"config", "template", "network-hub"}, {"config", "template", "network-agent"}, {"config", "template", "network-both"},
				{"config", "init", "--dir", filepath.Join(t.TempDir(), "rejected"), "--profile", "agent", "--dry-run"},
			} {
				runBuildCommand(t, binary, false, args...)
			}
			for _, field := range []string{"network: {}", "network-config: absent.yaml"} {
				config := filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(config, []byte("hooks: []\n"+field+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				for _, args := range [][]string{{"-c", config}, {"hooks", "validate", "--config", config}} {
					if output := runBuildCommand(t, binary, false, args...); !strings.Contains(output, "webhook 构建不支持") {
						t.Fatalf("expected build capability rejection, got %s", output)
					}
				}
			}
			bundle := filepath.Join(t.TempDir(), "config")
			runBuildCommand(t, binary, true, "config", "init", "--dir", bundle)
			runBuildCommand(t, binary, true, "hooks", "validate", "--config", filepath.Join(bundle, "webhook.yaml"))
			// A real trimmed server executes a preconfigured Hook and exposes no
			// transport or node-management endpoint, even with Admin enabled.
			echo, cleanup := buildHookecho(t)
			defer cleanup()
			dir := t.TempDir()
			marker := filepath.Join(dir, "executed")
			data, err := json.Marshal([]hook.Hook{{ID: "work", ExecuteCommand: echo, CaptureCommandOutput: true, PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "write=" + marker}}}})
			if err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(dir, "hooks.json")
			if err := os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
			cmd, logs, base := startWebhookServer(t, binary, config, "-admin", "-admin-totp-secret", "JBSWY3DPEHPK3PXP", "-admin-jwt-secret", "webhook-build-test-session-secret")
			defer killAndWait(cmd)
			status, _, err := doJSONHookRequestResult(base, "work")
			if err != nil || status != http.StatusOK {
				t.Fatalf("local Hook: status=%d err=%v logs=%s", status, err, logs.String())
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("local command did not execute: %v", err)
			}
			for _, path := range []string{"/__webhook_network/v1/control", "/__webhook_network/v1/data", "/__webhook_network/v1/share/node/file", "/admin/api/network/nodes"} {
				response, err := http.Get(base + path)
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if response.StatusCode != http.StatusNotFound {
					t.Errorf("excluded route %s returned %d", path, response.StatusCode)
				}
			}
			response, err := http.Get(base + "/admin/")
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("local Admin page returned %d", response.StatusCode)
			}
		})
	}
}

func TestPureWebhookDependencies(t *testing.T) {
	for _, entry := range []string{".", "./cmd/webhook"} {
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-tags", "webhook", "-deps", "-f", "{{.ImportPath}}", entry)
		cmd.Dir = "../.."
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("list webhook dependencies: %v\n%s", err, output)
		}
		dependencies := "\n" + string(output)
		for _, excluded := range []string{"github.com/xtulnx/webhook/internal/network", "github.com/gorilla/websocket"} {
			if strings.Contains(dependencies, "\n"+excluded+"\n") {
				t.Errorf("entry %s includes excluded runtime dependency %s", entry, excluded)
			}
		}
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-tags", "webhook", "-f", "{{join .GoFiles \"\\n\"}}", "./internal/app")
	cmd.Dir = "../.."
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list selected app sources: %v\n%s", err, output)
	}
	files := "\n" + string(output)
	for _, excluded := range []string{"agent_command.go", "agent_share.go", "agent_share_upload.go", "network_admin.go", "network_inventory.go", "network_routes.go", "role_network.go", "templates_network.go"} {
		if strings.Contains(files, "\n"+excluded+"\n") {
			t.Errorf("webhook build includes excluded implementation %s", excluded)
		}
	}
}

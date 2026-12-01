//go:build !agent

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
	"github.com/xtulnx/webhook/internal/network"
)

func buildRealHub(t *testing.T, entry string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-tags", "hub", "-ldflags=-X main.version=9.8.7", "-o", path, entry)
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build hub: %v\n%s", err, out)
	}
	return path
}
func hubCommand(t *testing.T, binary string, success bool, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil || (err == nil) != success {
		t.Fatalf("%v: %v timeout=%v\n%s", args, err, ctx.Err(), out)
	}
	return string(out)
}

func TestRealHubBuild(t *testing.T) {
	for _, entry := range []string{".", "./cmd/webhook"} {
		t.Run(entry, func(t *testing.T) {
			binary := buildRealHub(t, entry)
			var info buildinfo.Info
			if err := json.Unmarshal([]byte(hubCommand(t, binary, true, "-build-info")), &info); err != nil {
				t.Fatal(err)
			}
			if info.BinaryType != "hub" || info.Version != "9.8.7" || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
				t.Fatalf("identity=%+v", info)
			}
			for _, args := range [][]string{{"--help"}, {"config", "template", "list", "--json"}, {"config", "template", "global", "admin", "tls"}} {
				out := hubCommand(t, binary, true, args...)
				for _, forbidden := range []string{"webhook hooks", "webhook agent", "-hooks", "runtime-dir", "network-agent", "network-both", "execute-command"} {
					if strings.Contains(out, forbidden) {
						t.Errorf("%v advertises %s", args, forbidden)
					}
				}
			}
			for _, args := range [][]string{{"hooks", "test", "--execute"}, {"hooks", "validate"}, {"agent", "--help"}, {"-hooks", "absent"}, {"-runtime-dir", "absent"}, {"-command-timeout", "1s"}, {"config", "template", "hook"}, {"config", "template", "context"}, {"config", "template", "agent"}, {"config", "template", "both"}, {"config", "init", "--dir", filepath.Join(t.TempDir(), "bad"), "--profile", "global"}, {}} {
				hubCommand(t, binary, false, args...)
			}
			for _, field := range []string{"hooks: []", "hooks-dir: []", "runtime-dir: ''", "command-timeout: 1s", "hotreload: false"} {
				cfg := filepath.Join(t.TempDir(), "invalid.yaml")
				if err := os.WriteFile(cfg, []byte(field+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				hubCommand(t, binary, false, "-c", cfg)
			}
			for _, mode := range []string{"agent", "both"} {
				cfg := filepath.Join(t.TempDir(), "invalid-role.yaml")
				data := "network:\n  mode: " + mode + "\n  agent:\n    id: node\n    server: ws://127.0.0.1:9000\n    token: " + strings.Repeat("x", 32) + "\n"
				if err := os.WriteFile(cfg, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				hubCommand(t, binary, false, "-c", cfg)
			}
			dir := filepath.Join(t.TempDir(), "bundle")
			hubCommand(t, binary, true, "config", "init", "--dir", dir)
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 2 {
				t.Fatalf("hub init files=%v", entries)
			}
			for _, e := range entries {
				raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
				if strings.Contains(string(raw), "webhook hooks") || strings.HasPrefix(e.Name(), "hooks.") {
					t.Fatalf("local artifact: %s", e.Name())
				}
			}
			if entry == "./cmd/webhook" {
				testRealHubTransport(t, binary)
			}
		})
	}
}

func testRealHubTransport(t *testing.T, binary string) {
	t.Helper()
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	token := strings.Repeat("h", 32)
	secret := "JBSWY3DPEHPK3PXP"
	cfg := fmt.Sprintf("ip: 127.0.0.1\nport: %d\nadmin: true\nadmin-totp-secret: %s\nadmin-jwt-secret: fixture-only-secret\nupdate-enabled: false\nnetwork:\n  mode: hub\n  hub:\n    nodes:\n      - id: node\n        token: %s\n        services: [webhook]\n    hook_routes:\n      - path: /hooks/deploy\n        hook: deploy\n        agents: [node]\n", port, secret, token)
	path := filepath.Join(dir, "hub.yaml")
	if err = os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	// A default local Hook source must never be loaded by hub.
	if err = os.WriteFile(filepath.Join(dir, "hooks.json"), []byte("invalid Hook configuration"), 0600); err != nil {
		t.Fatal(err)
	}
	logfile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-c", path)
	cmd.Dir = dir
	cmd.Stdout = logfile
	cmd.Stderr = logfile
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = logfile.Close()
		if t.Failed() {
			out, _ := os.ReadFile(logfile.Name())
			t.Logf("hub: %s", out)
		}
	})
	client := &http.Client{Timeout: time.Second}
	base := "http://" + address
	request := func(method, path string, cookie *http.Cookie) (int, string) {
		req, _ := http.NewRequest(method, base+path, strings.NewReader("{}"))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, e := client.Do(req)
		if e != nil {
			return 0, e.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if code, _ := request("GET", "/status", nil); code == 200 {
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatal("hub failed to start without local Hooks")
	}
	if code, body := request("GET", "/status", nil); code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("empty Hub status: %d %s", code, body)
	}
	for _, tc := range []struct {
		path string
		code int
	}{{"/hooks/missing", 404}, {"/admin/api/config", 404}, {"/admin/api/network/nodes", 401}, {network.ControlPath, 401}, {network.DataPath, 401}, {"/hooks/deploy", 503}, {"/admin/assets/app.js", 404}} {
		if code, body := request("GET", tc.path, nil); code != tc.code {
			t.Fatalf("%s: %d %s", tc.path, code, body)
		}
	}
	if code, body := request("GET", "/admin/", nil); code != 200 || !strings.Contains(body, "Hub 管理") || strings.Contains(body, "/api/hooks") {
		t.Fatalf("hub UI: %d %s", code, body)
	}
	decoded, _ := decodeTOTPSecret(secret)
	code := hotpCode(decoded, uint64(time.Now().Unix()/30), 6)
	res, err := client.Post(base+"/admin/api/auth/login", "application/json", strings.NewReader(`{"code":"`+code+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || len(res.Cookies()) == 0 {
		t.Fatalf("login=%d", res.StatusCode)
	}
	cookie := res.Cookies()[0]
	for _, p := range []string{"/admin/api/status", "/admin/api/network/nodes", "/admin/api/update/status"} {
		if code, body := request("GET", p, cookie); code != 200 {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if code, body := request(method, "/admin/api/hooks", cookie); code != 404 {
			t.Fatalf("%s local mutation: %d %s", method, code, body)
		}
	}
	if code, _ := request("GET", "/admin/api/config", cookie); code != 404 {
		t.Fatalf("local config=%d", code)
	}
	if code, _ := request("POST", "/admin/api/update/check", cookie); code != 403 {
		t.Fatalf("disabled offline update check=%d", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentConfig, err := network.ParseConfig([]byte(fmt.Sprintf("mode: agent\nagent:\n  server: ws://%s\n  id: node\n  token: %s\n  with_webhook: true\n  webhook_only_via_hub: true\n", address, token)), dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- network.RunAgent(ctx, agentConfig.Agent, network.AgentOptions{Version: "fixture", Hooks: func() []network.HookInfo { return []network.HookInfo{{ID: "deploy"}} }, WebhookHandler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "agent:"+r.URL.Path+":"+r.Header.Get(network.ClientIPHeader))
		})})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("fixture Agent failed to stop")
		}
	})
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if code, body := request("POST", "/hooks/deploy", nil); code == 200 {
			if body != "agent:/hooks/deploy:127.0.0.1" {
				t.Fatalf("forward=%q", body)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("Hub did not forward to authenticated fixture Agent")
}

func TestHubBuildExcludesLocalImplementation(t *testing.T) {
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-tags", "hub", "-json", "./internal/app")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct{ GoFiles []string }
	if err = json.Unmarshal(out, &pkg); err != nil {
		t.Fatal(err)
	}
	for _, file := range pkg.GoFiles {
		if file == "execution.go" || file == "manage_command.go" || file == "admin_store.go" || file == "admin_hooks.go" || file == "admin_ui.go" || file == "role_network.go" || file == "runtime_control.go" || strings.HasPrefix(file, "command_") || strings.HasPrefix(file, "agent_") || strings.HasPrefix(file, "hook_") && file != "hook_inspection.go" {
			t.Errorf("hub includes local implementation %s", file)
		}
	}
	for _, entry := range []string{".", "./cmd/webhook"} {
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-tags", "hub", "-deps", entry)
		cmd.Dir = "../.."
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "github.com/fsnotify/fsnotify") {
			t.Errorf("hub entry %s includes Hook watcher dependency", entry)
		}
	}
}

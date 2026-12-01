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
)

func buildAgentArtifact(t *testing.T, tag, entry string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webhook")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	args := []string{"build"}
	if tag != "" {
		args = append(args, "-tags", tag)
	}
	args = append(args, "-ldflags=-X main.version=9.8.7", "-o", path, entry)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), args...)
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s %s: %v %s", tag, entry, err, out)
	}
	return path
}
func agentArtifactCommand(t *testing.T, binary string, success bool, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil || (err == nil) != success {
		t.Fatalf("%v: %v timeout=%v %s", args, err, ctx.Err(), out)
	}
	return string(out)
}
func TestRealAgentBuild(t *testing.T) {
	for _, entry := range []string{".", "./cmd/webhook"} {
		t.Run(entry, func(t *testing.T) {
			binary := buildAgentArtifact(t, "agent", entry)
			var info buildinfo.Info
			if err := json.Unmarshal([]byte(agentArtifactCommand(t, binary, true, "-build-info")), &info); err != nil {
				t.Fatal(err)
			}
			if info.BinaryType != "agent" || info.Version != "9.8.7" || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
				t.Fatalf("identity=%+v", info)
			}
			for _, args := range [][]string{{"--help"}, {"config", "template", "list", "--json"}, {"config", "template", "global", "agent"}} {
				out := agentArtifactCommand(t, binary, true, args...)
				for _, bad := range []string{"-admin", "-port ", "-ip ", "-secure", "-update-enabled", "network-hub", "network-both", "global|hub"} {
					if strings.Contains(out, bad) {
						t.Errorf("%v advertises %q", args, bad)
					}
				}
			}
			for _, args := range [][]string{{}, {"-admin"}, {"-port", "12345"}, {"-socket", "unused"}, {"-secure"}, {"config", "template", "hub"}, {"config", "template", "both"}, {"config", "template", "admin"}, {"config", "template", "tls"}} {
				agentArtifactCommand(t, binary, false, args...)
			}
			for _, field := range []string{"admin: false", "admin-path: local", "port: 12345", "socket: unused", "secure: false", "update-enabled: false"} {
				p := filepath.Join(t.TempDir(), "bad.yaml")
				if err := os.WriteFile(p, []byte(field+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				agentArtifactCommand(t, binary, false, "-c", p)
			}
			dir := filepath.Join(t.TempDir(), "bundle")
			agentArtifactCommand(t, binary, true, "config", "init", "--dir", dir)
			raw, err := os.ReadFile(filepath.Join(dir, "webhook.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"admin:", "port:", "mode: hub"} {
				if strings.Contains(string(raw), bad) {
					t.Fatalf("invalid Agent bundle: %s", raw)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "hooks.yaml")); err != nil {
				t.Fatal(err)
			}
			if entry == "./cmd/webhook" {
				testRealAgentExecution(t, binary)
			}
		})
	}
}

func testRealAgentExecution(t *testing.T, agent string) {
	t.Helper()
	hub := buildAgentArtifact(t, "hub", "./cmd/webhook")
	echo := buildAgentArtifact(t, "", "./internal/app/testdata/hookecho.go")
	dir := t.TempDir()
	token := strings.Repeat("a", 32)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	write := func(name, data string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	hubCfg := write("hub.yaml", fmt.Sprintf("ip: 127.0.0.1\nport: %d\nnetwork:\n  mode: hub\n  hub:\n    nodes:\n      - id: node\n        token: %s\n        services: [webhook]\n    hook_routes:\n      - path: /deploy\n        hook: work\n        agents: [node]\n      - path: /async\n        hook: async\n        agents: [node]\n", port, token))
	type running struct {
		cmd      *exec.Cmd
		done     chan error
		consumed bool
	}
	start := func(binary, config, name string) *running {
		t.Helper()
		log, err := os.Create(filepath.Join(dir, name+".log"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "-c", config)
		cmd.Dir = dir
		cmd.Stdout = log
		cmd.Stderr = log
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		r := &running{cmd: cmd, done: make(chan error, 1)}
		go func() { r.done <- cmd.Wait() }()
		t.Cleanup(func() {
			if !r.consumed {
				_ = cmd.Process.Kill()
				<-r.done
			}
			_ = log.Close()
			if t.Failed() {
				raw, _ := os.ReadFile(log.Name())
				t.Logf("%s: %s", name, raw)
			}
		})
		return r
	}
	start(hub, hubCfg, "hub")
	client := &http.Client{Timeout: 3 * time.Second}
	base := "http://" + address
	request := func(path string) (int, string) {
		res, err := client.Post(base+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if code, _ := request("/deploy"); code == 503 {
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatal("Hub failed to start")
	}
	completed := filepath.Join(dir, "completed")
	started := filepath.Join(dir, "started")
	asyncDone := filepath.Join(dir, "async-done")
	argument := func(value string) map[string]string { return map[string]string{"source": "string", "name": value} }
	hooks := []map[string]interface{}{
		{"id": "work", "execute-command": echo, "include-command-output-in-response": true, "pass-arguments-to-command": []map[string]string{argument("write=" + completed)}},
		{"id": "async", "execute-command": echo, "pass-arguments-to-command": []map[string]string{argument("write=" + started), argument("sleep=300ms"), argument("write=" + asyncDone)}},
	}
	raw, err := json.Marshal(hooks)
	if err != nil {
		t.Fatal(err)
	}
	hooksFile := write("hooks.json", string(raw))
	// Omit both Webhook switches: this must default to local execution via Hub.
	agentCfg := write("agent.yaml", fmt.Sprintf("verbose: true\nshutdown-timeout: 2s\nhooks: [%q]\nruntime-dir: %q\nnetwork:\n  mode: agent\n  agent:\n    id: node\n    token: %s\n    server: ws://%s\n", hooksFile, filepath.Join(dir, "run"), token, address))
	a := start(agent, agentCfg, "agent")
	worked := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if code, _ := request("/deploy"); code == 200 {
			worked = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !worked {
		t.Fatal("Agent did not execute preconfigured Hook")
	}
	if _, err := os.Stat(completed); err != nil {
		t.Fatal("business command not completed:", err)
	}
	// Private control works without enabling any HTTP Admin endpoint.
	agentArtifactCommand(t, agent, true, "hooks", "reload", "--config", agentCfg, "--working-directory", dir)
	for _, bad := range []string{"network:\n  mode: hub\n  hub: {}\n", "network:\n  mode: both\n"} {
		cfg := write("rejected.yaml", fmt.Sprintf("hooks: [%q]\n%s", hooksFile, bad))
		agentArtifactCommand(t, agent, false, "-c", cfg)
		agentArtifactCommand(t, agent, false, "hooks", "validate", "--config", cfg)
	}
	if runtime.GOOS != "windows" {
		if code, body := request("/async"); code != 200 {
			t.Fatalf("async=%d %s", code, body)
		}
		began := false
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(started); err == nil {
				began = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !began {
			t.Fatal("async command did not start")
		}
		if err := a.cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-a.done:
			a.consumed = true
			if err != nil {
				t.Fatalf("Agent graceful exit: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Agent did not stop")
		}
		if _, err := os.Stat(asyncDone); err != nil {
			t.Fatal("accepted async command lost during exit:", err)
		}
	}
}

func TestAgentBuildExcludesHubAndAdmin(t *testing.T) {
	for _, pkg := range []string{"./internal/app", "./internal/network"} {
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-tags", "agent", "-json", pkg)
		cmd.Dir = "../.."
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var info struct{ GoFiles, EmbedFiles []string }
		if err = json.Unmarshal(out, &info); err != nil {
			t.Fatal(err)
		}
		for _, file := range info.GoFiles {
			if pkg == "./internal/app" {
				switch file {
				case "role_network.go", "role_hub.go", "network_admin.go", "network_routes.go", "admin.go", "admin_hooks.go", "admin_login.go", "admin_ui.go", "admin_ui_hub.go", "admin_update.go":
					t.Errorf("Agent contains %s", file)
				}
			} else {
				switch file {
				case "hub.go", "ingress.go", "auth_hub.go", "share.go", "share_registration.go", "status.go":
					t.Errorf("Agent contains Hub implementation %s", file)
				}
			}
		}
		for _, file := range info.EmbedFiles {
			if strings.Contains(file, "adminui") || strings.Contains(file, "network-hub") || strings.Contains(file, "network-both") {
				t.Errorf("Agent embeds %s", file)
			}
		}
	}
}

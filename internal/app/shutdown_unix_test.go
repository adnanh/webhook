//go:build !windows && !hub && !agent

package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
)

func waitGracefulExit(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("service exit: %v", err)
		}
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("shutdown did not finish")
	}
}

func TestGracefulShutdown(t *testing.T) {
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	for _, tc := range []struct {
		name         string
		sync         bool
		sleep, grace string
		complete     bool
	}{
		{"async", false, "200ms", "2s", true},
		{"sync", true, "200ms", "2s", true},
		{"deadline", false, "5s", "50ms", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "completed")
			h := hook.Hook{ID: "work", ExecuteCommand: echo, CaptureCommandOutput: tc.sync, PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "sleep=" + tc.sleep}, {Source: hook.SourceString, Name: "write=" + marker}}}
			data, _ := json.Marshal([]hook.Hook{h})
			config := filepath.Join(dir, "hooks.json")
			if err := os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
			pidPath := filepath.Join(dir, "webhook.pid")
			cmd, logs, base := startWebhookServer(t, binary, config, "-shutdown-timeout="+tc.grace, "-pidfile="+pidPath)
			defer killAndWait(cmd)
			response := make(chan int, 1)
			go func() { status, _, _ := doJSONHookRequestResult(base, "work"); response <- status }()
			waitForBufferContains(t, logs, "executing", time.Second)
			waitGracefulExit(t, cmd)
			if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
				t.Fatalf("PID file not cleaned: %v", err)
			}
			status := <-response
			if status != 200 {
				t.Fatalf("request status=%d logs=%s", status, logs.String())
			}
			_, err := os.Stat(marker)
			if (err == nil) != tc.complete {
				t.Fatalf("completed=%v want=%v logs=%s", err == nil, tc.complete, logs.String())
			}
		})
	}
}

func TestGracefulShutdownAgentOnlyViaHub(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	marker := filepath.Join(dir, "completed")
	host, port := serverAddress(t)
	base := "http://" + net.JoinHostPort(host, port)
	token := strings.Repeat("x", 64)
	hubConfig := filepath.Join(dir, "hub.yaml")
	if err := os.WriteFile(hubConfig, []byte(fmt.Sprintf("mode: hub\nhub:\n  nodes:\n    - id: node\n      token: %s\n      services: [webhook]\n  hook_routes:\n    - path: /work\n      hook: work\n      agents: [node]\n", token)), 0600); err != nil {
		t.Fatal(err)
	}
	hub := exec.Command(binary, "-network-config", hubConfig, "-ip", host, "-port", port)
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(hub)
	waitForServerReady(t, net.JoinHostPort(host, port), http.DefaultClient)
	hooksPath := filepath.Join(dir, "hooks.json")
	data, _ := json.Marshal([]hook.Hook{{ID: "work", ExecuteCommand: echo, PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "write=" + started}, {Source: hook.SourceString, Name: "sleep=300ms"}, {Source: hook.SourceString, Name: "write=" + marker}}}})
	if err := os.WriteFile(hooksPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "agent.yaml")
	content := fmt.Sprintf("hooks: [%q]\nverbose: true\nshutdown-timeout: 2s\nnetwork:\n  mode: agent\n  agent:\n    id: node\n    token: %s\n    server: ws://%s\n    with_webhook: true\n    webhook_only_via_hub: true\n", hooksPath, token, net.JoinHostPort(host, port))
	if err := os.WriteFile(config, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	logs := &buffer{}
	agent := exec.Command(binary, "-c", config)
	agent.Stderr = logs
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(agent)
	accepted := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		res, err := http.Post(base+"/work", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode == 200 {
			accepted = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !accepted {
		t.Fatalf("agent not ready: %s", logs.String())
	}
	// The execution log precedes process creation. Wait for the business
	// process itself so startup latency does not consume the shutdown budget.
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(started); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("business command did not start: %s", logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("business command must still be in flight before shutdown: %v", err)
	}
	waitGracefulExit(t, agent)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("agent lost accepted task: %v logs=%s", err, logs.String())
	}
}

//go:build !windows && !webhook && !hub && !agent

package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/network"
)

func TestTemporaryShareIDReusableAfterInterruptAndExpiry(t *testing.T) {
	binary, cleanup := buildWebhook(t)
	t.Cleanup(cleanup)
	dir := t.TempDir()
	token := strings.Repeat("i", 64)
	cfg, err := network.ParseConfig([]byte("mode: hub\nhub:\n  nodes:\n    - id: share\n      token: "+token+"\n      services: [files]\n      allow_share_links: true\n"), dir)
	if err != nil {
		t.Fatal(err)
	}
	hub := network.NewHub(cfg.Hub)
	server := httptest.NewServer(hub)
	t.Cleanup(server.Close)
	t.Cleanup(hub.Close)
	file := filepath.Join(dir, "artifact.txt")
	if err := os.WriteFile(file, []byte("artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	start := func(id, duration string) (*exec.Cmd, string) {
		t.Helper()
		output, err := os.CreateTemp(dir, "agent-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = output.Close() })
		cmd := exec.Command(binary, "agent", "--server", "ws"+strings.TrimPrefix(server.URL, "http"),
			"--id", "share", "--token-env", "TEST_SHARE_SHUTDOWN_TOKEN", "--share-link",
			"--share-link-id", id, "--share", "pkg="+file, "--duration", duration)
		cmd.Env = append(webhookEnv(), "TEST_SHARE_SHUTDOWN_TOKEN="+token)
		cmd.Stdout, cmd.Stderr = output, output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { killAndWait(cmd) })
		return cmd, readAgentShareLinks(t, output.Name(), 1)[0]
	}
	_, other := start("office", "24h")
	for i := 0; i < 3; i++ {
		duration := "24h"
		if i == 1 {
			duration = "1s"
		}
		cmd, _ := start("release", duration)
		if i != 1 {
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("sharing did not stop cleanly: %v", err)
			}
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Fatal("sharing did not stop within the shutdown budget")
		}
		// Starting the next iteration immediately must reuse the same URL;
		// another process with the same node identity must keep serving.
		client := &http.Client{Timeout: time.Second}
		response, err := client.Get(other)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || string(body) != "artifact" {
			t.Fatal("stopping one share affected another process")
		}
	}
}

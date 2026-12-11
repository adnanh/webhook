//go:build !windows
// +build !windows

package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLogfileRotateOnSIGHUP(t *testing.T) {
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()

	webhookBin, cleanupWebhookFn := buildWebhook(t)
	defer cleanupWebhookFn()

	configPath, cleanupConfigFn := genConfig(t, hookecho, "test/hooks.json.tmpl")
	defer cleanupConfigFn()

	dir := t.TempDir()
	logFilePath := filepath.Join(dir, "webhook.log")
	rotatedPath := filepath.Join(dir, "webhook.log.1")

	ip, port := serverAddress(t)
	authority := fmt.Sprintf("%s:%s", ip, port)

	args := []string{
		fmt.Sprintf("-hooks=%s", configPath),
		fmt.Sprintf("-ip=%s", ip),
		fmt.Sprintf("-port=%s", port),
		fmt.Sprintf("-logfile=%s", logFilePath),
		"-debug",
	}

	cmd := exec.Command(webhookBin, args...)
	cmd.Env = webhookEnv()
	cmd.Args[0] = "webhook"
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start webhook: %s", err)
	}
	defer killAndWait(cmd)

	client := &http.Client{}
	waitForServerReady(t, authority, client)

	// Wait for signal watcher to be ready before sending SIGHUP.
	waitForLogContains(t, logFilePath, "os signal watcher ready")

	if err := os.Rename(logFilePath, rotatedPath); err != nil {
		t.Fatalf("failed to rotate log file: %v", err)
	}

	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatalf("failed to send SIGHUP: %v", err)
	}

	// After SIGHUP, webhook should reopen the log file at the original path.
	waitForLogContains(t, logFilePath, "attempting to reload hooks")

	resp, err := client.Get(fmt.Sprintf("http://%s/hooks/after-logrotate-check", authority))
	if err != nil {
		t.Fatalf("GET after SIGHUP failed: %v", err)
	}
	resp.Body.Close()

	// Both standard logger and debug dumper should write to the reopened file.
	waitForLogContains(t, logFilePath, "/hooks/after-logrotate-check")

	rotatedData, err := os.ReadFile(rotatedPath)
	if err != nil {
		t.Fatalf("failed to read rotated log file: %v", err)
	}
	if strings.Contains(string(rotatedData), "/hooks/after-logrotate-check") {
		t.Fatalf("post-rotation request was written to rotated log file instead of reopened log file")
	}
}

func waitForLogContains(t *testing.T, path, substr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), substr) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	data, err := os.ReadFile(path)
	t.Fatalf("timed out waiting for %q in %s (err=%v, content=%q)", substr, path, err, string(data))
}

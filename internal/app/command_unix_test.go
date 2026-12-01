//go:build !windows && !hub

package app

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
)

func TestCommandTreeHelper(t *testing.T) {
	stage := os.Getenv("WEBHOOK_TREE_STAGE")
	if stage == "" {
		return
	}
	marker := os.Getenv("WEBHOOK_TREE_MARKER")
	if stage == "grandchild" {
		if err := os.WriteFile(marker+".ready", []byte("ready"), 0600); err != nil {
			os.Exit(2)
		}
		time.Sleep(500 * time.Millisecond)
		if err := os.WriteFile(marker+".grandchild", []byte("survived"), 0600); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	next := "child"
	if stage == "child" {
		next = "grandchild"
	}
	executable, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	cmd := exec.Command(executable, "-test.run=^TestCommandTreeHelper$")
	for _, value := range os.Environ() {
		if len(value) >= len("WEBHOOK_TREE_STAGE=") && value[:len("WEBHOOK_TREE_STAGE=")] == "WEBHOOK_TREE_STAGE=" {
			continue
		}
		cmd.Env = append(cmd.Env, value)
	}
	cmd.Env = append(cmd.Env, "WEBHOOK_TREE_STAGE="+next)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		os.Exit(2)
	}
	if stage == "child" {
		time.Sleep(500 * time.Millisecond)
		if err := os.WriteFile(marker+".child", []byte("survived"), 0600); err != nil {
			os.Exit(2)
		}
	}
	if err := cmd.Wait(); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestCommandCancellationStopsDescendants(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "tree")
	h := &hook.Hook{ExecuteCommand: executable,
		PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "-test.run=^TestCommandTreeHelper$"}},
		PassEnvironmentToCommand: []hook.Argument{
			{Source: hook.SourceString, Name: "parent", EnvName: "WEBHOOK_TREE_STAGE"},
			{Source: hook.SourceString, Name: marker, EnvName: "WEBHOOK_TREE_MARKER"},
		}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := executeHookWithLogger(h, &hook.Request{RawRequest: httptest.NewRequest("POST", "/", nil).WithContext(ctx)}, true, func() {}, func(string, ...interface{}) {})
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		default:
		}
	})
	ready := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			ready = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled command succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("command cancellation stuck")
	}
	if !ready {
		t.Fatal("descendant did not start")
	}
	time.Sleep(750 * time.Millisecond)
	for _, suffix := range []string{".child", ".grandchild"} {
		if _, err := os.Stat(marker + suffix); !os.IsNotExist(err) {
			t.Fatalf("descendant survived cancellation: %s err=%v", suffix, err)
		}
	}
}

//go:build !hub && !agent

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ghodss/yaml"
	"github.com/xtulnx/webhook/internal/hook"
)

func TestStrictHookRuntimeDiagnostics(t *testing.T) {
	for _, raw := range []string{
		"- id: work\n  unknown: private-secret\n",
		"- id: work\n  id: duplicate\n",
		"- id: work\n  command-timeout: private-secret\n",
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.yaml")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, runtimeErr := loadHookFile(path, false, true)
		var out, diagnostics bytes.Buffer
		code := runHooksCommand([]string{"validate", "--file", path}, &out, &diagnostics)
		if runtimeErr == nil || code != 1 || strings.TrimSpace(diagnostics.String()) != runtimeErr.Error() {
			t.Fatalf("runtime=%v CLI=%d/%s", runtimeErr, code, &diagnostics)
		}
		if strings.Contains(runtimeErr.Error(), "private-secret") {
			t.Fatal("strict diagnostics exposed configuration value")
		}
	}
}

func TestStrictDirectoryReloadPreservesInvalidFile(t *testing.T) {
	resetHookSourceTestState(t)
	*strictHookValidation = true
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.yaml")
	writeHookIDs(t, path, "old")
	hooksDirectories = hook.HooksFiles{dir}
	if err := initializeHookSources(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("- id: new\n  typo: private-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := syncHooksDirectory(dir); err == nil {
		t.Fatal("strict rescan accepted unknown field")
	}
	if matchLoadedHook("old") == nil || matchLoadedHook("new") != nil || len(hookLoadFailures) != 1 {
		t.Fatal("invalid file replaced previous snapshot")
	}
	writeHookIDs(t, path, "new")
	if err := syncHooksDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if matchLoadedHook("new") == nil || matchLoadedHook("old") != nil || len(hookLoadFailures) != 0 {
		t.Fatal("corrected file did not load")
	}
}

func TestWebhookStrictHookValidation(t *testing.T) {
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			data, err := json.Marshal([]map[string]interface{}{{"id": "work", "execute-command": echo, "include-command-output-in-response": true, "future-option": "private-secret"}})
			if err != nil {
				t.Fatal(err)
			}
			if format == "yaml" {
				data, err = yaml.JSONToYAML(data)
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "hooks."+format)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			cmd, _, base := startWebhookServer(t, binary, path)
			status, _ := doJSONHookRequest(t, base, "work")
			killAndWait(cmd)
			if status != 200 {
				t.Fatalf("compatibility status=%d", status)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			pid := filepath.Join(t.TempDir(), "webhook.pid")
			strict := exec.CommandContext(ctx, binary, "-hooks", path, "-strict-hook-validation", "-verbose", "-port=0", "-pidfile", pid)
			output, err := strict.CombinedOutput()
			if err == nil || ctx.Err() != nil || strict.ProcessState.ExitCode() != 1 || !strings.Contains(string(output), "配置解析失败") || strings.Contains(string(output), "private-secret") {
				t.Fatalf("strict startup err=%v output=%s", err, output)
			}
			if _, err := os.Stat(pid); !os.IsNotExist(err) {
				t.Fatalf("failed startup left PID file: %v", err)
			}
		})
	}
}

func TestManagementRejectsNormalizedDuplicateIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(path, []byte(`[{"id":"work"},{"id":" work "}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalHooks(localHookOptions{File: path}); err == nil {
		t.Fatal("CLI accepted IDs the runtime rejects")
	}
}

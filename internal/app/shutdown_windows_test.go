//go:build !hub && !agent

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
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
	"golang.org/x/sys/windows"
)

// Give the fixture its own hidden console. CTRL_C_EVENT is broadcast only to
// that console, never to the developer's terminal or the outer test process.
func TestWindowsConsoleShutdown(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestWindowsConsoleShutdownHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "WEBHOOK_WINDOWS_CONSOLE_HELPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console fixture: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
}

func windowsConsoleInterrupt(t *testing.T, cmd *exec.Cmd, wantExit ...int) {
	t.Helper()
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")
	if result, _, err := proc.Call(0, 1); result == 0 {
		t.Fatal(err)
	}
	defer proc.Call(0, 0)
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		if len(wantExit) != 0 {
			code = wantExit[0]
		}
		if cmd.ProcessState.ExitCode() != code {
			t.Fatalf("service exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("shutdown exceeded its budget")
	}
}

func TestWindowsConsoleShutdownHelper(t *testing.T) {
	if os.Getenv("WEBHOOK_WINDOWS_CONSOLE_HELPER") != "1" {
		return
	}
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	t.Run("cli-cancel-tree", func(t *testing.T) {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		marker := filepath.Join(dir, "tree")
		h := hook.Hook{ID: "work", ExecuteCommand: executable,
			PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "-test.run=^TestWindowsCommandTreeHelper$"}},
			PassEnvironmentToCommand: []hook.Argument{
				{Source: hook.SourceString, Name: "parent", EnvName: "WEBHOOK_WINDOWS_TREE_STAGE"},
				{Source: hook.SourceString, Name: marker, EnvName: "WEBHOOK_WINDOWS_TREE_MARKER"},
			}}
		data, err := json.Marshal([]hook.Hook{h})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "hooks.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		logs := &buffer{}
		cmd := exec.Command(binary, "hooks", "test", "--file", path, "--id", "work", "--execute", "--timeout", "10s")
		cmd.Stdout, cmd.Stderr = logs, logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer killAndWait(cmd)
		ready := false
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(marker + ".ready"); err == nil {
				ready = true
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !ready {
			t.Fatalf("CLI command never started: %s", logs.String())
		}
		var processes []windows.Handle
		for _, stage := range []string{"parent", "child", "grandchild"} {
			raw, err := os.ReadFile(marker + "." + stage)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(process)
			processes = append(processes, process)
		}
		windowsConsoleInterrupt(t, cmd, 1)
		for _, process := range processes {
			if status, err := windows.WaitForSingleObject(process, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
				t.Fatalf("CLI descendant survived: status=%d error=%v logs=%s", status, err, logs.String())
			}
		}
	})
	for _, tc := range []struct {
		name                   string
		sync, viaHub, complete bool
		sleep, grace           string
	}{
		{"async-drain", false, false, true, "500ms", "3s"},
		{"sync-drain", true, false, true, "500ms", "3s"},
		{"grace-expired", false, false, false, "10s", "50ms"},
		{"agent-drain", false, true, true, "500ms", "3s"},
		{"agent-grace-expired", false, true, false, "10s", "50ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.viaHub && !supportsNetwork {
				t.Skip("requires network build")
			}
			dir := t.TempDir()
			marker, ready := filepath.Join(dir, "completed"), filepath.Join(dir, "started")
			h := hook.Hook{ID: "work", ExecuteCommand: echo, CaptureCommandOutput: tc.sync,
				PassArgumentsToCommand: []hook.Argument{
					{Source: hook.SourceString, Name: "write=" + ready},
					{Source: hook.SourceString, Name: "sleep=" + tc.sleep},
					{Source: hook.SourceString, Name: "write=" + marker},
				}}
			data, err := json.Marshal([]hook.Hook{h})
			if err != nil {
				t.Fatal(err)
			}
			hooksPath := filepath.Join(dir, "hooks.json")
			if err := os.WriteFile(hooksPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			pidPath, runtimeDir := filepath.Join(dir, "webhook.pid"), filepath.Join(dir, "runtime")
			host, port := serverAddress(t)
			address := net.JoinHostPort(host, port)
			base := "http://" + address
			args := []string{"-hooks", hooksPath, "-ip", host, "-port", port, "-verbose", "-shutdown-timeout=" + tc.grace, "-pidfile", pidPath, "-runtime-dir", runtimeDir}
			if tc.viaHub {
				token := strings.Repeat("x", 64)
				hubConfig := filepath.Join(dir, "hub.yaml")
				content := fmt.Sprintf("mode: hub\nhub:\n  nodes:\n    - id: node\n      token: %s\n      services: [webhook]\n  hook_routes:\n    - path: /work\n      hook: work\n      agents: [node]\n", token)
				if err := os.WriteFile(hubConfig, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				hub := exec.Command(binary, "-network-config", hubConfig, "-ip", host, "-port", port)
				// Keep Hub running when the Agent's console receives Ctrl+C.
				hub.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
				if err := hub.Start(); err != nil {
					t.Fatal(err)
				}
				defer killAndWait(hub)
				waitForServerReady(t, address, http.DefaultClient)
				agentConfig := filepath.Join(dir, "agent.yaml")
				content = fmt.Sprintf("mode: agent\nagent:\n  id: node\n  token: %s\n  server: ws://%s\n  with_webhook: true\n  webhook_only_via_hub: true\n", token, address)
				if err := os.WriteFile(agentConfig, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "-network-config", agentConfig)
			}
			logs := &buffer{}
			cmd := exec.Command(binary, args...)
			cmd.Stdout, cmd.Stderr = logs, logs
			cmd.Env = webhookEnv()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer killAndWait(cmd)
			if !tc.viaHub {
				waitForServerReady(t, address, http.DefaultClient)
			}
			response := make(chan error, 1)
			go func() {
				client := &http.Client{Timeout: 8 * time.Second}
				path := "/hooks/work"
				if tc.viaHub {
					path = "/work"
				}
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
					res, err := client.Post(base+path, "application/json", strings.NewReader("{}"))
					if err != nil {
						response <- err
						return
					}
					_, _ = io.Copy(io.Discard, res.Body)
					res.Body.Close()
					if res.StatusCode == 200 {
						response <- nil
						return
					}
					if !tc.viaHub || res.StatusCode != 503 {
						response <- fmt.Errorf("HTTP %d", res.StatusCode)
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				response <- fmt.Errorf("agent never became ready")
			}()
			started := false
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
				if _, err := os.Stat(ready); err == nil {
					started = true
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if !started {
				t.Fatalf("command never started: %s", logs.String())
			}
			windowsConsoleInterrupt(t, cmd)
			if err := <-response; err != nil {
				t.Fatalf("request: %v logs=%s", err, logs.String())
			}
			if !strings.Contains(logs.String(), "shutdown requested") {
				t.Fatalf("drain path not entered: %s", logs.String())
			}
			if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
				t.Fatalf("PID file retained: %v", err)
			}
			if records, err := filepath.Glob(filepath.Join(runtimeDir, "*.instance")); err != nil || len(records) != 0 {
				t.Fatalf("runtime records retained: %v %v", records, err)
			}
			_, err = os.Stat(marker)
			if (err == nil) != tc.complete {
				t.Fatalf("completed=%t want=%t logs=%s", err == nil, tc.complete, logs.String())
			}
			if !tc.complete && !strings.Contains(logs.String(), "shutdown grace expired") {
				t.Fatalf("deadline not exercised: %s", logs.String())
			}
			if tc.viaHub {
				if conn, err := net.DialTimeout("tcp", address, time.Second); err != nil {
					t.Fatalf("Hub stopped with Agent: %v", err)
				} else {
					conn.Close()
				}
			} else if conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond); err == nil {
				conn.Close()
				t.Fatal("listener retained after exit")
			}
		})
	}
}

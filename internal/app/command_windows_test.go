//go:build !hub

package app

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/xtulnx/webhook/internal/hook"
	"golang.org/x/sys/windows"
)

func TestWindowsCommandTreeHelper(t *testing.T) {
	stage := os.Getenv("WEBHOOK_WINDOWS_TREE_STAGE")
	if stage == "" {
		return
	}
	marker := os.Getenv("WEBHOOK_WINDOWS_TREE_MARKER")
	if err := os.WriteFile(marker+"."+stage, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(2)
	}
	if stage == "grandchild" {
		_ = os.WriteFile(marker+".ready", []byte("ready"), 0600)
		time.Sleep(30 * time.Second)
		_ = os.WriteFile(marker+".survived", []byte("survived"), 0600)
		os.Exit(0)
	}
	next := "child"
	if stage == "child" {
		next = "grandchild"
	}
	executable, _ := os.Executable()
	child := exec.Command(executable, "-test.run=^TestWindowsCommandTreeHelper$")
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "WEBHOOK_WINDOWS_TREE_STAGE=") {
			child.Env = append(child.Env, v)
		}
	}
	child.Env = append(child.Env, "WEBHOOK_WINDOWS_TREE_STAGE="+next)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		os.Exit(2)
	}
	if stage == "parent" && os.Getenv("WEBHOOK_WINDOWS_TREE_EXIT") == "1" {
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(marker + ".ready"); err == nil {
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
		os.Exit(2)
	}
	if err := child.Wait(); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestWindowsCommandTreeCleanup(t *testing.T) {
	for _, mode := range []string{"request-cancel", "timeout", "shutdown", "parent-exit"} {
		t.Run(mode, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "tree")
			h := &hook.Hook{ExecuteCommand: executable,
				PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "-test.run=^TestWindowsCommandTreeHelper$"}},
				PassEnvironmentToCommand: []hook.Argument{
					{Source: hook.SourceString, Name: "parent", EnvName: "WEBHOOK_WINDOWS_TREE_STAGE"},
					{Source: hook.SourceString, Name: marker, EnvName: "WEBHOOK_WINDOWS_TREE_MARKER"},
				}}
			if mode == "parent-exit" {
				h.PassEnvironmentToCommand = append(h.PassEnvironmentToCommand, hook.Argument{Source: hook.SourceString, Name: "1", EnvName: "WEBHOOK_WINDOWS_TREE_EXIT"})
			}
			if mode == "timeout" {
				h.CommandTimeout = "2s"
			}
			old := serviceExecutions
			serviceExecutions = newExecutionTracker()
			defer func() { serviceExecutions.cancel(); serviceExecutions = old }()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := executeHookWithLogger(h, &hook.Request{RawRequest: httptest.NewRequest("POST", "/", nil).WithContext(ctx)}, true, func() {}, func(string, ...interface{}) {})
				done <- err
			}()
			ready := false
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
				if _, err := os.Stat(marker + ".ready"); err == nil {
					ready = true
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			var processes []windows.Handle
			if ready {
				for _, stage := range []string{"child", "grandchild"} {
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
			}
			if mode == "shutdown" {
				serviceExecutions.cancel()
			} else if mode == "request-cancel" || !ready {
				cancel()
			}
			select {
			case err := <-done:
				if mode != "parent-exit" && err == nil {
					t.Fatal("cancelled command succeeded")
				}
			case <-time.After(4 * time.Second):
				cancel()
				t.Fatal("command cleanup stuck")
			}
			if !ready {
				t.Fatal("descendants did not start")
			}
			for _, process := range processes {
				if status, err := windows.WaitForSingleObject(process, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
					t.Fatalf("descendant survived: status=%d error=%v", status, err)
				}
			}
		})
	}
}

func TestWindowsCommandJobFailureAndHandleCleanup(t *testing.T) {
	// Isolate the process-wide handle count from the integration suite's Go
	// runtime worker-pool growth; retain the same small leak threshold.
	if os.Getenv("WEBHOOK_WINDOWS_HANDLE_HELPER") != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(executable, "-test.run=^TestWindowsCommandJobFailureAndHandleCleanup$")
		cmd.Env = append(os.Environ(), "WEBHOOK_WINDOWS_HANDLE_HELPER=1", "GOMAXPROCS=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("handle fixture: %v\n%s", err, out)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "invalid.exe")
	if err := os.WriteFile(path, []byte("not a PE executable"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		_ = runHookCommand(exec.Command(path))
	}
	runtime.GC()
	before := uint32(0)
	if err := windowsTestHandleCount(&before); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := runHookCommand(exec.Command(path)); err == nil {
			t.Fatal("invalid executable started")
		}
	}
	after := uint32(0)
	if err := windowsTestHandleCount(&after); err != nil {
		t.Fatal(err)
	}
	if after > before+4 {
		t.Fatalf("handle leak: before=%d after=%d", before, after)
	}
}

func TestWindowsCommandSupervisorHelper(t *testing.T) {
	if os.Getenv("WEBHOOK_WINDOWS_SUPERVISOR") != "1" {
		return
	}
	if os.Getenv("WEBHOOK_WINDOWS_SUPERVISOR_STAGE") == "startup" {
		job, err := newHookCommandJob()
		if err != nil {
			os.Exit(2)
		}
		defer windows.CloseHandle(job)
		parent, err := newHookJobParent(job)
		if err != nil {
			os.Exit(2)
		}
		defer windows.CloseHandle(parent.Process)
		marker := os.Getenv("WEBHOOK_WINDOWS_TREE_MARKER")
		if err := os.WriteFile(marker+".startup", []byte(strconv.FormatUint(uint64(parent.ProcessId), 10)), 0600); err != nil {
			os.Exit(2)
		}
		time.Sleep(30 * time.Second) // Paused before starting any business command.
		return
	}
	executable, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	cmd := exec.Command(executable, "-test.run=^TestWindowsCommandTreeHelper$")
	cmd.Env = append(os.Environ(), "WEBHOOK_WINDOWS_TREE_STAGE=parent")
	if err := runHookCommand(cmd); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestWindowsJobParentStartupCleanup(t *testing.T) {
	if parent, err := newHookJobParent(0); err == nil {
		windows.TerminateProcess(parent.Process, 1)
		windows.CloseHandle(parent.Process)
		t.Fatal("invalid job accepted")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "tree")
	supervisor := exec.Command(executable, "-test.run=^TestWindowsCommandSupervisorHelper$")
	supervisor.Env = append(os.Environ(), "WEBHOOK_WINDOWS_SUPERVISOR=1", "WEBHOOK_WINDOWS_SUPERVISOR_STAGE=startup", "WEBHOOK_WINDOWS_TREE_MARKER="+marker)
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(supervisor)
	var pid int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(marker + ".startup"); err == nil {
			pid, _ = strconv.Atoi(string(raw))
			if pid != 0 {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("startup parent did not appear")
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(parent)
	if err := supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = supervisor.Wait()
	if status, err := windows.WaitForSingleObject(parent, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("startup process survived: status=%d error=%v", status, err)
	}
}

func TestWindowsCommandTreeStopsWhenSupervisorDies(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "tree")
	supervisor := exec.Command(executable, "-test.run=^TestWindowsCommandSupervisorHelper$")
	supervisor.Env = append(os.Environ(), "WEBHOOK_WINDOWS_SUPERVISOR=1", "WEBHOOK_WINDOWS_TREE_MARKER="+marker)
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(supervisor)
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			ready = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !ready {
		t.Fatal("descendants did not start")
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
	if err := supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = supervisor.Wait()
	for _, process := range processes {
		if status, err := windows.WaitForSingleObject(process, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatalf("descendant survived supervisor: status=%d error=%v", status, err)
		}
	}
}

func windowsTestHandleCount(count *uint32) error {
	result, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(count)))
	if result == 0 {
		return fmt.Errorf("process handle count: %w", err)
	}
	return nil
}

//go:build !hub && !agent

package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/hook"
)

func TestTotalExecutionConcurrency(t *testing.T) {
	savedSlots, savedLimit := totalExecutionSlots, *maxConcurrency
	t.Cleanup(func() { totalExecutionSlots, *maxConcurrency = savedSlots, savedLimit })
	totalExecutionSlots = make(chan struct{}, 2)
	*maxConcurrency = 1
	a := &hook.Hook{ID: t.Name() + "-a"}
	b := &hook.Hook{ID: t.Name() + "-b"}
	releaseA, err := acquireHookExecutionSlot(a)
	if err != nil {
		t.Fatal(err)
	}
	// A per-Hook rejection must return the total slot it acquired.
	if _, err := acquireHookExecutionSlot(a); !errors.Is(err, errHookConcurrencyLimit) {
		t.Fatalf("per-Hook error=%v", err)
	}
	releaseB, err := acquireHookExecutionSlot(b)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	c := &hook.Hook{ID: t.Name() + "-c", MaxConcurrency: &zero}
	if _, err := acquireHookExecutionSlot(c); !errors.Is(err, errTotalConcurrencyLimit) {
		t.Fatalf("total error=%v", err)
	}
	releaseA()
	releaseC, err := acquireHookExecutionSlot(c)
	if err != nil {
		t.Fatal(err)
	}
	releaseB()
	releaseC()
	if len(totalExecutionSlots) != 0 {
		t.Fatal("total capacity leaked")
	}
}

func TestTotalExecutionSlotReleasedOnPreparationFailure(t *testing.T) {
	saved := totalExecutionSlots
	t.Cleanup(func() { totalExecutionSlots = saved })
	totalExecutionSlots = make(chan struct{}, 1)
	h := &hook.Hook{ID: t.Name(), ExecuteCommand: filepath.Join(t.TempDir(), "missing-command")}
	if _, err := handleHook(h, &hook.Request{}); err == nil {
		t.Fatal("expected failure")
	}
	if len(totalExecutionSlots) != 0 {
		t.Fatal("failed command retained total slot")
	}
	status, _ := hookExecutionErrorStatus(errTotalConcurrencyLimit)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", status)
	}
}

func TestExecutionHelperProcess(t *testing.T) {
	if os.Getenv("WEBHOOK_EXECUTION_HELPER") != "1" {
		return
	}
	if err := os.WriteFile(os.Getenv("WEBHOOK_EXECUTION_MARKER"), []byte("started"), 0600); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestExecutionRejectsIncompleteInputs(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := hook.Argument{Source: hook.SourceQuery, Name: "missing"}
	for _, kind := range []string{"argument", "environment", "file", "base64", "temporary-file"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			h := &hook.Hook{
				ExecuteCommand: executable, CommandWorkingDirectory: dir,
				PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "-test.run=^TestExecutionHelperProcess$"}},
				PassEnvironmentToCommand: []hook.Argument{
					{Source: hook.SourceString, Name: "1", EnvName: "WEBHOOK_EXECUTION_HELPER"},
					{Source: hook.SourceString, Name: marker, EnvName: "WEBHOOK_EXECUTION_MARKER"},
				},
			}
			switch kind {
			case "argument":
				h.PassArgumentsToCommand = append(h.PassArgumentsToCommand, missing)
			case "environment":
				h.PassEnvironmentToCommand = append(h.PassEnvironmentToCommand, missing)
			case "file":
				h.PassFileToCommand = []hook.Argument{missing}
			case "base64":
				h.PassFileToCommand = []hook.Argument{{Source: hook.SourceString, Name: "aGVsbG8=invalid", EnvName: "INPUT", Base64Decode: true}}
			case "temporary-file":
				// Fail after staging one valid file; it must be cleaned on return.
				h.PassFileToCommand = []hook.Argument{
					{Source: hook.SourceString, Name: "data", EnvName: "INPUT"},
					{Source: hook.SourceString, Name: "data", EnvName: "invalid/name"},
				}
			}
			released := false
			_, err := executeHookWithLogger(h, &hook.Request{}, true, func() { released = true }, func(string, ...interface{}) {})
			if err == nil || !released {
				t.Fatalf("err=%v released=%v", err, released)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("command was started: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files remain: %v, %v", entries, err)
			}
		})
	}
}

func TestCommandOutputCapture(t *testing.T) {
	for _, limit := range []int{0, 4, 8, 9} {
		b := &commandOutput{limit: limit}
		for _, part := range []string{"abcd", "efgh", ""} {
			if n, err := b.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("write returned %d, %v", n, err)
			}
		}
		want := "abcdefgh"
		if limit > 0 && limit < len(want) {
			want = want[:limit]
		}
		if b.String() != want || b.truncated != (limit > 0 && limit < 8) {
			t.Fatalf("limit=%d output=%q truncated=%v", limit, b.String(), b.truncated)
		}
	}
}

func TestNegativeCommandOutputLimit(t *testing.T) {
	saved, savedTimeout := *commandOutputLimit, defaultExecTimeout
	t.Cleanup(func() { *commandOutputLimit, defaultExecTimeout = saved, savedTimeout })
	*commandOutputLimit = -1
	if err := initExecutionSettings(); err == nil || !strings.Contains(err.Error(), "command-output-limit") {
		t.Fatalf("unexpected validation result: %v", err)
	}
}

func TestHubHealthWithoutLocalHooks(t *testing.T) {
	resetHookSourceTestState(t)
	for _, hasHub := range []bool{false, true} {
		for _, failures := range []int{0, 1} {
			hookLoadFailures = make(map[string]hookLoadFailure)
			if failures > 0 {
				hookLoadFailures["broken"] = hookLoadFailure{Err: "failed"}
			}
			want := "degraded"
			if hasHub && failures == 0 {
				want = "ok"
			}
			w := httptest.NewRecorder()
			statusHandler(hasHub)(w, httptest.NewRequest(http.MethodGet, "/status", nil))
			if !strings.Contains(w.Body.String(), `"status":"`+want+`"`) {
				t.Fatalf("hasHub=%v failures=%d: %s", hasHub, failures, w.Body.String())
			}
			w = httptest.NewRecorder()
			adminStatusHandler(hasHub)(w, httptest.NewRequest(http.MethodGet, "/admin/api/status", nil))
			if !strings.Contains(w.Body.String(), `"status":"`+want+`"`) {
				t.Fatalf("admin hasHub=%v failures=%d: %s", hasHub, failures, w.Body.String())
			}
		}
	}
}

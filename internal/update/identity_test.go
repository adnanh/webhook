package update

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
)

func buildIdentityFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	const program = `package main
import("fmt";"os";"strings";"time")
func main(){
 arg:=os.Args[1]
 if trace:=os.Getenv("WEBHOOK_PROBE_TRACE");trace!="" {f,_:=os.OpenFile(trace,os.O_CREATE|os.O_WRONLY|os.O_APPEND,0600);if f!=nil {fmt.Fprintln(f,arg);f.Close()}}
 mode:=os.Getenv("WEBHOOK_PROBE_MODE")
 if arg=="-build-info" {
  switch mode {
  case "legacy":fmt.Fprintln(os.Stderr,"flag provided but not defined: -build-info");os.Exit(2)
  case "error":os.Exit(1)
  case "unknown-error":fmt.Fprintln(os.Stderr,"identity unavailable");os.Exit(2)
  case "unknown-prefix":fmt.Fprintln(os.Stderr,"flag provided but not defined: -build-info-extra");os.Exit(2)
  case "overflow":fmt.Print(strings.Repeat("x",65537));return
  case "timeout":time.Sleep(10*time.Second);return
  }
  exe,_:=os.Executable()
  info:=os.Getenv("WEBHOOK_PROBE_JSON")
  if exe==os.Getenv("WEBHOOK_PROBE_TARGET") {info=os.Getenv("WEBHOOK_PROBE_TARGET_JSON")}
  fmt.Print(info);return
 }
 fmt.Print("webhook version 1.2.3\n")
}`
	if err := os.WriteFile(source, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "probe")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", binary, source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture build: %v %s", err, out)
	}
	return binary
}

func identityJSON(t *testing.T, info buildinfo.Info) string {
	t.Helper()
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestInspectExecutableIdentityAndLegacy(t *testing.T) {
	binary := buildIdentityFixture(t)
	for _, kind := range []string{"modern", "legacy", "json", "schema", "product", "repository", "type", "os", "arch", "version", "error", "unknown-error", "unknown-prefix", "overflow", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			info := buildinfo.Current("1.2.3")
			mode := ""
			switch kind {
			case "schema":
				info.SchemaVersion = 99
			case "product":
				info.Product = "foreign"
			case "repository":
				info.Repository = ""
			case "type":
				info.BinaryType = "unknown"
			case "os":
				info.OS = "wrong"
			case "arch":
				info.Arch = "wrong"
			case "version":
				info.Version = "invalid"
			case "legacy", "error", "unknown-error", "unknown-prefix", "overflow", "timeout":
				mode = kind
			}
			raw := identityJSON(t, info)
			if kind == "json" {
				raw = "not JSON"
			}
			t.Setenv("WEBHOOK_PROBE_MODE", mode)
			t.Setenv("WEBHOOK_PROBE_JSON", raw)
			trace := filepath.Join(t.TempDir(), "calls")
			t.Setenv("WEBHOOK_PROBE_TRACE", trace)
			ctx := context.Background()
			if kind == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			got, err := inspectExecutable(ctx, binary)
			valid := kind == "modern" || kind == "legacy"
			if (err == nil) != valid {
				t.Fatalf("identity=%+v err=%v", got, err)
			}
			expected := buildinfo.Current("1.2.3")
			if kind == "legacy" {
				expected.BinaryType = buildinfo.TypeFull
			}
			if valid && got != expected {
				t.Fatalf("identity=%+v", got)
			}
			calls, _ := os.ReadFile(trace)
			if kind != "legacy" && strings.Contains(string(calls), "-version") {
				t.Fatal("invalid identity downgraded to legacy")
			}
			if kind == "legacy" && string(calls) != "-build-info\n-version\n" {
				t.Fatalf("legacy calls=%q", calls)
			}
		})
	}
}

func TestLocalUpdateIdentityPreservesTarget(t *testing.T) {
	binary := buildIdentityFixture(t)
	raw, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "installed")
	if runtime.GOOS == "windows" {
		target += ".exe"
	}
	if err := os.WriteFile(target, raw, 0755); err != nil {
		t.Fatal(err)
	}
	// The updater resolves target symlinks before executing it. Match that
	// identity here, including macOS /var -> /private/var temporary paths.
	canonicalTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBHOOK_PROBE_TARGET", canonicalTarget)
	t.Setenv("WEBHOOK_PROBE_TARGET_JSON", identityJSON(t, buildinfo.Current("1.2.3")))
	bad := buildinfo.Current("1.2.4")
	bad.BinaryType = "hub"
	if buildinfo.BinaryType == buildinfo.TypeHub {
		bad.BinaryType = buildinfo.TypeFull
	}
	t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, bad))
	stateDir := filepath.Join(t.TempDir(), "state")
	if _, err := ApplyLocal(context.Background(), binary, target, stateDir); err == nil {
		t.Fatal("cross-type update accepted")
	}
	if _, err := os.Stat(target + ".previous"); !os.IsNotExist(err) {
		t.Fatal("rejected update altered backup")
	}
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatal("rejected update wrote state")
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != string(raw) {
		t.Fatal("target modified")
	}
	t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, buildinfo.Current("1.2.4")))
	state, err := ApplyLocal(context.Background(), binary, target, stateDir)
	if err != nil || state.CurrentVersion != "1.2.3" || state.InstalledVersion != "1.2.4" {
		t.Fatalf("update state=%+v err=%v", state, err)
	}
}

func TestDownloadedExecutableRequiresExactIdentity(t *testing.T) {
	binary := buildIdentityFixture(t)
	for _, tc := range []struct {
		version, kind string
		valid         bool
	}{
		{"1.2.3", "full", true}, {"1.2.30", "full", false}, {"1.2.3", "agent", false},
	} {
		info := buildinfo.Current(tc.version)
		info.BinaryType = tc.kind
		t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, info))
		err := probeBinary(context.Background(), binary, "v1.2.3")
		if (err == nil) != tc.valid {
			t.Fatalf("identity=%+v err=%v", info, err)
		}
	}
}

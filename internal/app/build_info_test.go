//go:build !hub && !agent

package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/buildinfo"
)

func TestBuildInfoBothEntrypoints(t *testing.T) {
	for _, entry := range []string{".", "./cmd/webhook"} {
		t.Run(entry, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "webhook")
			if runtime.GOOS == "windows" {
				binary += ".exe"
			}
			build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), append([]string{"build"}, testBuildArgs("-ldflags=-X main.version=9.8.7", "-o", binary, entry)...)...)
			build.Dir = "../.."
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v %s", err, out)
			}
			pid := filepath.Join(dir, "webhook.pid")
			control := filepath.Join(dir, "runtime")
			for _, flag := range []string{"-build-info", "--build-info"} {
				var out, errs bytes.Buffer
				cmd := exec.Command(binary, flag, "-pidfile", pid, "-runtime-dir", control, "-max-body-size=-1")
				cmd.Stdout, cmd.Stderr = &out, &errs
				if err := cmd.Run(); err != nil {
					t.Fatalf("query: %v %s", err, &errs)
				}
				var got buildinfo.Info
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatalf("identity JSON: %v %s", err, &out)
				}
				if got.Version != "9.8.7" || got.SchemaVersion != 1 || got.Product != "webhook" || got.BinaryType != buildinfo.BinaryType || got.OS != runtime.GOOS || got.Arch != runtime.GOARCH || got.Repository != "xtulnx/webhook" {
					t.Fatalf("identity=%+v", got)
				}
				if errs.Len() != 0 || strings.Contains(out.String(), dir) {
					t.Fatalf("unexpected diagnostics or local paths: stdout=%s stderr=%s", &out, &errs)
				}
				for _, path := range []string{pid, control} {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Fatalf("identity query created runtime resource %s: %v", path, err)
					}
				}
			}
			out, err := exec.Command(binary, "-version").Output()
			if err != nil || string(out) != "webhook version 9.8.7\n" {
				t.Fatalf("legacy version changed: %v %q", err, out)
			}
			for _, other := range []string{"-version", "-list-cipher-suites"} {
				cmd := exec.Command(binary, "-build-info", other)
				if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 2 {
					t.Fatalf("conflicting queries accepted: %v", err)
				}
			}
		})
	}
}

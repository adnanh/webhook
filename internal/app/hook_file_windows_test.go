//go:build !hub && !agent

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
	"golang.org/x/sys/windows"
)

func TestWindowsHookReplacementRejectsEditDuringRetry(t *testing.T) {
	for _, changed := range []string{"target", "other-source"} {
		t.Run(changed, func(t *testing.T) {
			dir := t.TempDir()
			target, other := filepath.Join(dir, "hooks.yaml"), filepath.Join(dir, "other.yaml")
			original, external := "- id: original\n", "- id: external\n"
			if err := os.WriteFile(target, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(other, []byte("- id: other\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var snapshots []hookDiskSnapshot
			for _, path := range []string{target, other} {
				s, err := readHookSnapshot(path)
				if err != nil {
					t.Fatal(err)
				}
				snapshots = append(snapshots, s)
			}
			writer, err := os.OpenFile(target, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			edited := make(chan error, 1)
			go func() {
				defer writer.Close()
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
					matches, _ := filepath.Glob(filepath.Join(dir, ".webhook-write-*"))
					if len(matches) != 0 {
						time.Sleep(100 * time.Millisecond)
						if changed == "target" {
							_, err := writer.WriteAt([]byte(external), 0)
							edited <- err
						} else {
							edited <- os.WriteFile(other, []byte(external), 0600)
						}
						return
					}
					time.Sleep(time.Millisecond)
				}
				edited <- os.ErrDeadlineExceeded
			}()
			_, err = commitHookSnapshot(snapshots, target, hook.Hooks{{ID: "replacement"}})
			if editErr := <-edited; editErr != nil {
				t.Fatal(editErr)
			}
			if err == nil || !strings.Contains(err.Error(), "concurrently") {
				t.Fatalf("concurrent edit not rejected: %v", err)
			}
			want := original
			if changed == "target" {
				want = external
			}
			if raw, err := os.ReadFile(target); err != nil || string(raw) != want {
				t.Fatalf("target=%q error=%v", raw, err)
			}
			if changed != "target" {
				if raw, err := os.ReadFile(other); err != nil || string(raw) != external {
					t.Fatalf("external source=%q error=%v", raw, err)
				}
			}
		})
	}
}

func TestWindowsHookReplacementWithOpenReader(t *testing.T) {
	for _, temporary := range []bool{true, false} {
		t.Run(map[bool]string{true: "temporary", false: "persistent"}[temporary], func(t *testing.T) {
			dir := t.TempDir()
			target, source := filepath.Join(dir, "hooks.yaml"), filepath.Join(dir, "replacement")
			for path, data := range map[string]string{target: "original", source: "replacement"} {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reader, err := os.Open(target) // Go's reader does not share DELETE.
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			closed := make(chan struct{})
			if temporary {
				go func() { time.Sleep(75 * time.Millisecond); reader.Close(); close(closed) }()
			}
			started := time.Now()
			err = replaceHookFile(source, target, true)
			if temporary {
				<-closed
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || time.Since(started) > 2*time.Second {
				t.Fatalf("persistent reader: error=%v elapsed=%v", err, time.Since(started))
			}
			want := "original"
			if temporary {
				want = "replacement"
			}
			raw, err := os.ReadFile(target)
			if err != nil || string(raw) != want {
				t.Fatalf("target=%q error=%v, want %q", raw, err, want)
			}
			if !temporary {
				if raw, err := os.ReadFile(source); err != nil || string(raw) != "replacement" {
					t.Fatalf("source lost on failure: %q %v", raw, err)
				}
			}
		})
	}
}

func TestWindowsHookTransactionPreservesSecurity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.yaml")
	original := "# retained in backup\n- id: original\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	sddl, err := runtimeSecurity()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	security := func(path string) string {
		t.Helper()
		const flags = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	before := security(path)
	snapshot, err := readHookSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockHookDirectories([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	backup, err := commitHookSnapshot([]hookDiskSnapshot{snapshot}, path, hook.Hooks{{ID: "updated"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, backup} {
		if after := security(file); after != before {
			t.Fatalf("security changed for %s: before=%s after=%s", file, before, after)
		}
	}
	if raw, err := os.ReadFile(backup); err != nil || string(raw) != original {
		t.Fatalf("backup=%q error=%v", raw, err)
	}
}

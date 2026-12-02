//go:build !windows && !hub

package app

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/hook"
)

func TestCommandIdentityResolution(t *testing.T) {
	if identity, err := resolveCommandIdentity("", ""); err != nil || identity != nil {
		t.Fatalf("inherit: identity=%+v err=%v", identity, err)
	}
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{account.Username, account.Uid} {
		identity, err := resolveCommandIdentity(name, strconv.Itoa(os.Getegid()))
		if err != nil || identity.uid != os.Geteuid() || identity.gid != os.Getegid() {
			t.Fatalf("identity=%+v err=%v", identity, err)
		}
		cmd := exec.Command("unused")
		cmd.Cancel = func() error { return nil }
		configureCommandCancellation(cmd)
		identity.configure(cmd)
		if !cmd.SysProcAttr.Setpgid {
			t.Fatal("identity configuration lost process-group cancellation")
		}
		if os.Geteuid() != 0 && cmd.SysProcAttr.Credential != nil {
			t.Fatal("same identity should not require privileged syscalls")
		}
	}
	if _, err := resolveCommandIdentity("webhook-user-that-does-not-exist", ""); err == nil {
		t.Fatal("unknown user accepted")
	}
	if _, err := resolveCommandIdentity("", "webhook-group-that-does-not-exist"); err == nil {
		t.Fatal("unknown group accepted")
	}
	if os.Geteuid() != 0 {
		if _, err := resolveCommandIdentity("0", "0"); err == nil {
			t.Fatal("unprivileged UID change accepted")
		}
		if _, err := resolveCommandIdentity("", strconv.Itoa(os.Getegid()+1)); err == nil {
			t.Fatal("unprivileged GID change accepted")
		}
	}
}

func TestCommandIdentityExecution(t *testing.T) {
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	checkIdentityExecution(t, account, strconv.Itoa(os.Getegid()))
}

func TestCommandIdentityPrivilegedExecution(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to verify a real UID/GID switch")
	}
	account, err := user.Lookup("nobody")
	if err != nil {
		t.Skip("nobody account unavailable")
	}
	checkIdentityExecution(t, account, account.Gid)
}

func checkIdentityExecution(t *testing.T, account *user.User, gid string) {
	t.Helper()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	uidBefore, gidBefore := os.Geteuid(), os.Getegid()
	dir, err := os.MkdirTemp("", "webhook-identity-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// The command must be able to traverse the working directory after switching.
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("artifact", "artifact.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("uploaded"))
	_ = w.Close()
	for _, memory := range []int64{0, 1 << 20} {
		raw := httptest.NewRequest("POST", "/", bytes.NewReader(body.Bytes()))
		raw.Header.Set("Content-Type", w.FormDataContentType())
		if err := raw.ParseMultipartForm(memory); err != nil {
			t.Fatal(err)
		}
		h := &hook.Hook{ExecuteCommand: shell, CommandWorkingDirectory: dir, CommandUser: account.Uid, CommandGroup: gid, KeepFileEnvironment: true,
			PassArgumentsToCommand: []hook.Argument{
				{Source: hook.SourceString, Name: "-c"},
				{Source: hook.SourceString, Name: `id -u; id -g; printf '%s\n%s\n%s\n' "$USER" "$LOGNAME" "$HOME"; cat "$INPUT"; cat "$HOOK_FILE_ARTIFACT"`},
			},
			PassFileToCommand: []hook.Argument{{Source: hook.SourceString, Name: "mapped", EnvName: "INPUT"}},
		}
		out, err := executeHookWithIdentityDefaults(h, &hook.Request{RawRequest: raw}, true, func() {}, t.Logf, 0, "", "")
		want := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\nmappeduploaded", account.Uid, gid, account.Username, account.Username, account.HomeDir)
		if err != nil || out != want {
			t.Fatalf("memory=%d output=%q want=%q err=%v", memory, out, want, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("temporary input files leaked: %v %v", entries, err)
		}
	}
	if os.Geteuid() != uidBefore || os.Getegid() != gidBefore {
		t.Fatal("command execution changed server identity")
	}
}

func TestCommandIdentityFailureDoesNotExecute(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/started"
	h := &hook.Hook{ExecuteCommand: "/bin/sh", CommandUser: "webhook-user-that-does-not-exist",
		PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "-c"}, {Source: hook.SourceString, Name: "touch " + marker}},
	}
	released := false
	_, err := executeHookWithIdentityDefaults(h, &hook.Request{}, true, func() { released = true }, t.Logf, 0, "", "")
	if err == nil || !strings.Contains(err.Error(), "command-user") || !released {
		t.Fatalf("err=%v released=%v", err, released)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("command started despite identity failure")
	}
}

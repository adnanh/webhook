//go:build !hub && !agent

package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/hook"
)

const configAdminTestHost = "127.0.0.1:19000"

func testConfigurationAdmin(t *testing.T, content string) (*configAdmin, http.Handler, *http.Cookie) {
	t.Helper()
	restore := setupAdminTestState(t)
	t.Cleanup(restore)
	dir := t.TempDir()
	path := filepath.Join(dir, "webhook.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	s := &configAdmin{path: path, directory: dir, token: strings.Repeat("a", 64)}
	handler := s.handler(configAdminTestHost)
	response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/auth/login", map[string]string{"code": s.token}, nil)
	if response.Code != http.StatusOK || len(response.Result().Cookies()) != 1 {
		t.Fatalf("login failed: %d %s", response.Code, response.Body)
	}
	return s, handler, response.Result().Cookies()[0]
}

func configurationAdminRequest(t *testing.T, handler http.Handler, method, path string, body interface{}, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, "http://"+configAdminTestHost+path, bytes.NewReader(data))
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func configurationAdminDocument(t *testing.T, handler http.Handler, cookie *http.Cookie) configurationDocument {
	t.Helper()
	response := configurationAdminRequest(t, handler, http.MethodGet, "/admin/api/service-config", nil, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("read: %d %s", response.Code, response.Body)
	}
	var document configurationDocument
	if err := json.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	return document
}

func TestConfigAdminConfigurationSave(t *testing.T) {
	original := "# keep this comment\r\nport: 9000\r\nhooks: []\r\nsecure: true\r\n"
	s, handler, cookie := testConfigurationAdmin(t, original)
	document := configurationAdminDocument(t, handler, cookie)
	if document.Content != original || document.Path != s.path || document.Revision == "" || document.ValidationError != "" {
		t.Fatalf("unexpected document: %+v", document)
	}
	updated := strings.ReplaceAll(original, "9000", "9001")
	response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": updated, "revision": document.Revision}, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("save: %d %s", response.Code, response.Body)
	}
	var saved configurationDocument
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{s.path: updated, saved.Backup: original} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("wrong contents for %s: %v", path, err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("permissions changed for %s: %v", path, err)
			}
		}
	}
	if *secure || *adminEnabled || lenLoadedHooks() != 0 || saved.Revision == document.Revision {
		t.Fatal("configuration was applied to the temporary process or revision did not change")
	}
	response = configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": original, "revision": document.Revision}, cookie)
	if response.Code != http.StatusConflict {
		t.Fatal("stale editor overwrote a newer version")
	}
	if err := os.WriteFile(s.path, []byte("port: 9002\n"), 0600); err != nil {
		t.Fatal(err)
	}
	response = configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": original, "revision": saved.Revision}, cookie)
	if response.Code != http.StatusConflict {
		t.Fatal("external edit was overwritten")
	}
	backups, err := filepath.Glob(s.path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("conflicts created backups: %v %v", backups, err)
	}
}

func TestConfigAdminAuthenticationAndRouteBoundary(t *testing.T) {
	s, handler, cookie := testConfigurationAdmin(t, "hooks: []\n")
	for _, path := range []string{"/admin/api/config", "/admin/api/service-config"} {
		if response := configurationAdminRequest(t, handler, http.MethodGet, path, nil, nil); response.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated read %s: %d", path, response.Code)
		}
	}
	if response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{}, nil); response.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated configuration write accepted")
	}
	if response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/auth/login", map[string]string{"code": "wrong"}, nil); response.Code != http.StatusUnauthorized {
		t.Fatal("invalid temporary token accepted")
	}
	page := configurationAdminRequest(t, handler, http.MethodGet, "/admin/", nil, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "临时访问令牌") || strings.Contains(page.Body.String(), s.token) {
		t.Fatal("login page missing or leaked its token")
	}
	for _, path := range []string{"/hooks/danger", "/status", "/__webhook_network/v1/control", "/admin/api/update/status", "/admin/api/network/nodes"} {
		if response := configurationAdminRequest(t, handler, http.MethodGet, path, nil, cookie); response.Code != http.StatusNotFound {
			t.Fatalf("unwanted route registered: %s returned %d", path, response.Code)
		}
	}
	for _, modify := range []func(*http.Request){
		func(r *http.Request) { r.Host = "attacker.example" },
		func(r *http.Request) { r.Header.Set("Origin", "http://attacker.example") },
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+configAdminTestHost+"/admin/api/service-config", nil)
		r.AddCookie(cookie)
		modify(r)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal("foreign host or origin accepted")
		}
	}
	for _, address := range []string{"0.0.0.0:9000", "[::]:9000", "localhost:9000", "192.0.2.1:9000", ":9000"} {
		if validateConfigAdminListen(address) == nil {
			t.Fatalf("non-loopback listen accepted: %s", address)
		}
	}
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		if err := validateConfigAdminListen(address); err != nil {
			t.Fatal(err)
		}
	}
	response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/auth/logout", nil, cookie)
	if response.Code != http.StatusOK || configurationAdminRequest(t, handler, http.MethodGet, "/admin/api/service-config", nil, cookie).Code != http.StatusUnauthorized {
		t.Fatal("logout did not revoke the session")
	}
}

func TestConfigAdminConfigurationValidationAndRepair(t *testing.T) {
	s, handler, cookie := testConfigurationAdmin(t, "port: [broken\n")
	document := configurationAdminDocument(t, handler, cookie)
	if document.ValidationError == "" {
		t.Fatal("invalid existing configuration was not exposed for repair")
	}
	for _, content := range []string{
		"port: private-invalid-value\n", "unknown: private-invalid-value\n", "port: 1\nport: 2\n", "[]\n", "null\n",
		"port: 1\n---\nport: 2\n", "hooks: [true]\n", "logfile: true\n", "debug: [true]\n",
		"network: {mode: hub, hub: {unknown: private-invalid-value}}\n", "network: {mode: hub}\nnetwork-config: other.yaml\n",
	} {
		response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": content, "revision": document.Revision}, cookie)
		if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "private-invalid-value") {
			t.Fatalf("invalid config accepted or value leaked: %d %s", response.Code, response.Body)
		}
	}
	response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": "# repaired\nhooks: []\n", "revision": document.Revision}, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("repair failed: %d %s", response.Code, response.Body)
	}
	// Network credentials and certificate files need not be available to edit.
	if _, err := validateEditableConfiguration(s.path, []byte("network: {mode: agent, agent: {server: 'wss://example.invalid', token_file: absent}}\ncert: absent\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := validateEditableConfiguration("webhook.json", []byte(`{"hooks":[],"port":9000}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := validateEditableConfiguration("webhook.json", []byte("port: 9000")); err == nil {
		t.Fatal("YAML was accepted for a JSON target")
	}
	if _, err := validateEditableConfiguration(s.path, []byte(strings.Repeat(" ", maxConfigurationBytes+1))); err == nil {
		t.Fatal("oversized configuration accepted")
	}
}

func TestConfigAdminHookEditingAndSourceChanges(t *testing.T) {
	s, handler, cookie := testConfigurationAdmin(t, "hooks: [hooks.yaml]\n")
	path := filepath.Join(s.directory, "hooks.yaml")
	if err := os.WriteFile(path, []byte("- id: old\n  execute-command: definitely-do-not-execute\n"), 0600); err != nil {
		t.Fatal(err)
	}
	response := configurationAdminRequest(t, handler, http.MethodGet, "/admin/api/config", nil, cookie)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "definitely-do-not-execute") {
		t.Fatalf("Hook source was not loaded: %s", response.Body)
	}
	if response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/hooks", adminHookMutationRequest{File: filepath.Join(s.directory, "unlisted.yaml"), Hook: hook.Hook{ID: "new"}}, cookie); response.Code != http.StatusNotFound {
		t.Fatal("unlisted Hook file was writable")
	}
	no := false
	h := hook.Hook{ID: "new", ExecuteCommand: "definitely-do-not-execute", CommandInheritEnvironment: &no}
	for _, step := range []struct{ method, id string }{{http.MethodPost, ""}, {http.MethodPut, "new"}, {http.MethodDelete, "new"}} {
		response := configurationAdminRequest(t, handler, step.method, "/admin/api/hooks", adminHookMutationRequest{File: path, CurrentID: step.id, Hook: h}, cookie)
		if response.Code != http.StatusOK && response.Code != http.StatusCreated {
			t.Fatalf("Hook %s failed: %d %s", step.method, response.Code, response.Body)
		}
		if step.method == http.MethodPut {
			hs := readHooksFileForTest(t, path)
			if hs.Match("new").CommandInheritEnvironment == nil || *hs.Match("new").CommandInheritEnvironment {
				t.Fatal("explicit false was lost when saving")
			}
		}
	}
	if lenLoadedHooks() != 0 {
		t.Fatal("configuration editing populated runtime hooks")
	}
	document := configurationAdminDocument(t, handler, cookie)
	response = configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": "hooks: [hooks.yaml]\ntemplate: true\n", "revision": document.Revision}, cookie)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body)
	}
	if response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/hooks", adminHookMutationRequest{File: path, Hook: h}, cookie); response.Code != http.StatusConflict {
		t.Fatal("template Hook was writable")
	}
	response = configurationAdminRequest(t, handler, http.MethodGet, "/admin/api/config", nil, cookie)
	var state adminHooksState
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil || !state.ReadOnly {
		t.Fatal("template state was not marked read-only")
	}
}

func TestConfigAdminRejectsSymlinkTarget(t *testing.T) {
	s, handler, cookie := testConfigurationAdmin(t, "hooks: []\n")
	document := configurationAdminDocument(t, handler, cookie)
	target := filepath.Join(s.directory, "target.yaml")
	if err := os.Rename(s.path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, s.path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": "hooks: []\nport: 9001\n", "revision": document.Revision}, cookie)
	if response.Code != http.StatusConflict {
		t.Fatal("symlink configuration target accepted")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != document.Content {
		t.Fatal("symlink target was modified")
	}
}

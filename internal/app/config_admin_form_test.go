//go:build !hub && !agent

package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigAdminStructuredConfiguration(t *testing.T) {
	original := "# original comment\r\nport: 0\r\nmax-body-size: 9007199254740993\r\nhooks: hooks.yaml\r\nadmin: false\r\nadmin-jwt-secret: ''\r\ncommand-inherit-environment: false\r\nnetwork:\r\n  mode: both\r\n  hub:\r\n    max_sessions: 128\r\n    agent_groups: {release: [edge]}\r\n  agent:\r\n    with_webhook: false\r\n    forwards: [{listen: '127.0.0.1:9001', to: 'edge/ssh', protocol: tcp}]\r\n"
	s, handler, cookie := testConfigurationAdmin(t, original)
	document := configurationAdminDocument(t, handler, cookie)
	if document.Schema["port"].Kind != "integer" || document.Schema["admin"].Kind != "boolean" || document.Schema["hooks"].Item.Kind != "string" {
		t.Fatal("missing scalar/list controls")
	}
	if document.Schema["network"].Fields["hub"].Fields["nodes"].Item.Fields["token_env"].Kind != "string" || document.Schema["network"].Fields["agent"].Fields["with_webhook"].Kind != "boolean" {
		t.Fatal("missing nested network controls")
	}
	if document.Values["port"] != "0" || document.Values["admin"] != "false" || document.Values["admin-jwt-secret"] != "" || document.Values["command-inherit-environment"] != "false" {
		t.Fatal("zero, false or empty values were replaced with defaults")
	}
	if _, exists := document.Values["debug"]; exists {
		t.Fatal("unset fields were populated with defaults")
	}
	if hooks := document.Values["hooks"].([]interface{}); len(hooks) != 1 || hooks[0] != "hooks.yaml" {
		t.Fatal("scalar Hook source was not represented as a list")
	}
	preview := func(content string, changes interface{}, unset []string) configurationDocument {
		t.Helper()
		response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/service-config/preview", map[string]interface{}{"content": content, "changes": changes, "unset": unset}, cookie)
		if response.Code != http.StatusOK {
			t.Fatalf("preview: %d %s", response.Code, response.Body)
		}
		var result configurationDocument
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if unchanged := preview(original, nil, nil); unchanged.Content != original {
		t.Fatal("switching editor modes without edits changed the original bytes")
	}
	network := document.Values["network"].(map[string]interface{})
	hub := network["hub"].(map[string]interface{})
	if document.Values["max-body-size"] != "9007199254740993" {
		t.Fatal("large integer was rounded in form data")
	}
	hub["nodes"] = []interface{}{map[string]interface{}{"id": "edge", "token_env": "EDGE_TOKEN", "allow_share_links": "false", "services": []interface{}{"webhook"}}}
	changed := preview(original, map[string]interface{}{"port": "9100", "debug": "true", "network": network}, []string{"admin-jwt-secret"})
	if changed.Values["port"] != "9100" || changed.Values["debug"] != "true" || changed.Values["admin"] != "false" || !strings.Contains(changed.Content, "\r\n") {
		t.Fatal("structured changes lost types or line endings")
	}
	if _, exists := changed.Values["admin-jwt-secret"]; exists {
		t.Fatal("unset field was retained")
	}
	if changed.Values["max-body-size"] != "9007199254740993" {
		t.Fatal("unchanged large integer was rounded")
	}
	data, err := os.ReadFile(s.path)
	backups, globErr := filepath.Glob(s.path + ".backup-*")
	if err != nil || string(data) != original || globErr != nil || len(backups) != 0 || lenLoadedHooks() != 0 {
		t.Fatal("preview wrote a file or applied runtime configuration")
	}
	response := configurationAdminRequest(t, handler, http.MethodPut, "/admin/api/service-config", map[string]string{"content": changed.Content, "revision": document.Revision}, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("save: %d %s", response.Code, response.Body)
	}
	if saved := configurationAdminDocument(t, handler, cookie); saved.Values["port"] != "9100" || saved.Values["admin"] != "false" {
		t.Fatal("saved structured data did not round-trip")
	}
}

func TestConfigAdminStructuredJSONAndValidation(t *testing.T) {
	original := `{"hooks":[],"admin":false,"network":{"mode":"agent","agent":{"token_env":"TOKEN","with_webhook":false}}}`
	s, handler, cookie := testConfigurationAdmin(t, original)
	s.path = filepath.Join(s.directory, "webhook.json")
	if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/service-config/preview", map[string]interface{}{"content": original, "changes": map[string]interface{}{"port": "9100"}}, cookie)
	var result configurationDocument
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || !json.Valid([]byte(result.Content)) || !strings.Contains(result.Content, `"with_webhook": false`) {
		t.Fatalf("JSON preview lost nested values: %d %s", response.Code, response.Body)
	}
	for _, changes := range []interface{}{
		map[string]interface{}{"unknown": "private-invalid"},
		map[string]interface{}{"port": "private-invalid"},
		map[string]interface{}{"admin": "private-invalid"},
		map[string]interface{}{"hooks": "private-invalid"},
		map[string]interface{}{"network": map[string]interface{}{"unknown": "private-invalid"}},
	} {
		response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/service-config/preview", map[string]interface{}{"content": original, "changes": changes}, cookie)
		if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "private-invalid") {
			t.Fatalf("invalid form data accepted or leaked: %d %s", response.Code, response.Body)
		}
	}
	for _, unset := range [][]string{{"unknown"}, {"port"}} {
		response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/service-config/preview", map[string]interface{}{"content": original, "changes": map[string]string{"port": "9100"}, "unset": unset}, cookie)
		if response.Code != http.StatusBadRequest {
			t.Fatal("unknown or conflicting removal accepted")
		}
	}
	if response := configurationAdminRequest(t, handler, http.MethodPost, "/admin/api/service-config/preview", map[string]string{"content": original}, nil); response.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated preview accepted")
	}
}

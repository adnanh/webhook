package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/hook"
	"github.com/xtulnx/webhook/internal/networkconfig"
)

func TestHTTPRoutesWithoutNetwork(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	savedHooks, savedStatus := *hooksURLPrefix, *statusURLPrefix
	savedWhitelist, savedBlacklist := parsedAccessWhitelist, parsedAccessBlacklist
	defer func() {
		*hooksURLPrefix, *statusURLPrefix = savedHooks, savedStatus
		parsedAccessWhitelist, parsedAccessBlacklist = savedWhitelist, savedBlacklist
	}()
	*hooksURLPrefix, *statusURLPrefix = "hooks", "status"
	parsedAccessWhitelist, parsedAccessBlacklist = nil, nil
	handler := newHTTPHandler(roleRoutes{registerLocalHooks: registerLocalHookRoutes})
	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/", http.StatusOK, "OK"},
		{"/status", http.StatusOK, `"status":"degraded"`},
		{"/hooks/missing", http.StatusNotFound, "Hook not found."},
		{networkconfig.ControlPath, http.StatusNotFound, "404 page not found"},
		{networkconfig.DataPath, http.StatusNotFound, "404 page not found"},
		{"/admin/api/network/nodes", http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
				t.Fatalf("status=%d body=%q; want %d containing %q", w.Code, w.Body.String(), tc.code, tc.body)
			}
		})
	}
}

func TestHTTPRoutesWithoutLocalHooks(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	savedPrefix := *hooksURLPrefix
	savedWhitelist, savedBlacklist := parsedAccessWhitelist, parsedAccessBlacklist
	defer func() {
		*hooksURLPrefix = savedPrefix
		parsedAccessWhitelist, parsedAccessBlacklist = savedWhitelist, savedBlacklist
	}()
	*hooksURLPrefix = "hooks"
	parsedAccessWhitelist, parsedAccessBlacklist = nil, nil
	loadedHooksMu.Lock()
	loadedHooksFromFiles["test"] = hook.Hooks{{ID: "local", HTTPMethods: []string{http.MethodPost}}}
	loadedHooksMu.Unlock()
	for _, tc := range []struct {
		name string
		role roleRoutes
		code int
	}{
		{"unmounted", roleRoutes{}, http.StatusNotFound},
		{"mounted", roleRoutes{registerLocalHooks: registerLocalHookRoutes}, http.StatusMethodNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := newHTTPHandler(tc.role)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hooks/local", nil))
			if w.Code != tc.code {
				t.Fatalf("status=%d body=%q; want %d", w.Code, w.Body.String(), tc.code)
			}
		})
	}
}

//go:build !hub && !agent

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
		{"/hooks", http.StatusNotFound, "404 page not found"},
		{"/hooks/", http.StatusNotFound, "404 page not found"},
		{"/hooks/missing", http.StatusNotFound, "404 page not found"},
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

func TestAdminRoutesWithoutHookManagement(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	savedWhitelist, savedBlacklist := parsedAccessWhitelist, parsedAccessBlacklist
	defer func() { parsedAccessWhitelist, parsedAccessBlacklist = savedWhitelist, savedBlacklist }()
	parsedAccessWhitelist, parsedAccessBlacklist = nil, nil
	*adminEnabled = true
	cookie := loginCookieForTest(t)
	for _, mounted := range []bool{false, true} {
		role := roleRoutes{hasHub: true}
		if mounted {
			role.registerHookManagement = registerAdminHookRoutes
		}
		handler := newHTTPHandler(role)
		for _, authenticated := range []bool{false, true} {
			for _, tc := range []struct {
				method, path string
				validCode    int
			}{
				{http.MethodGet, "/api/config", http.StatusOK},
				{http.MethodPost, "/api/hooks", http.StatusBadRequest},
				{http.MethodPut, "/api/hooks", http.StatusBadRequest},
				{http.MethodDelete, "/api/hooks", http.StatusBadRequest},
				{http.MethodGet, "/api/status", http.StatusOK},
				{http.MethodGet, "/api/update/status", http.StatusOK},
			} {
				req := httptest.NewRequest(tc.method, "/admin"+tc.path, strings.NewReader("{}"))
				if authenticated {
					req.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				want := tc.validCode
				if !authenticated {
					want = http.StatusUnauthorized
				}
				if !mounted && (tc.path == "/api/config" || tc.path == "/api/hooks") {
					want = http.StatusNotFound
				}
				if w.Code != want {
					t.Errorf("mounted=%v authenticated=%v %s %s: status=%d body=%q want=%d", mounted, authenticated, tc.method, tc.path, w.Code, w.Body.String(), want)
				}
			}
		}
	}
}

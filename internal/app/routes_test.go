package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	handler := newHTTPHandler(roleRoutes{})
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

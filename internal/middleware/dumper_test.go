package middleware

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDumperResponseStatus(t *testing.T) {
	tests := []struct {
		name           string
		handler        http.HandlerFunc
		expectedStatus string
	}{
		{
			name: "implicit 200 on Write without WriteHeader",
			handler: func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "OK")
			},
			expectedStatus: "< [req1] 200 OK\n",
		},
		{
			name: "implicit 200 on empty response",
			handler: func(w http.ResponseWriter, r *http.Request) {
			},
			expectedStatus: "< [req1] 200 OK\n",
		},
		{
			name: "explicit WriteHeader status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, "Hook not found.")
			},
			expectedStatus: "< [req1] 404 Not Found\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dump bytes.Buffer
			mw := Dumper(&dump)(tt.handler)

			req := httptest.NewRequest(http.MethodGet, "http://localhost:9000/hooks/test", nil)
			req = req.WithContext(context.WithValue(req.Context(), RequestIDKey, "req1"))
			rec := httptest.NewRecorder()

			mw.ServeHTTP(rec, req)

			if !strings.Contains(dump.String(), tt.expectedStatus) {
				t.Fatalf("expected dump to contain %q, got:\n%s", tt.expectedStatus, dump.String())
			}
		})
	}
}

//go:build !hub && !agent

package app

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func slowRequest(t *testing.T, handler http.Handler, method, path string) int {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: test\r\nContent-Length: 100\r\n\r\nx", method, path)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal("slow request not rejected:", err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func TestRequestBodyDeadlineRejectsSlowUpload(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	*adminEnabled = true
	saved := *readBodyTimeout
	*readBodyTimeout = 25 * time.Millisecond
	defer func() { *readBodyTimeout = saved }()
	handler := newHTTPHandler(roleRoutes{})
	if status := slowRequest(t, handler, "POST", "/admin/api/auth/login"); status != 408 {
		t.Fatalf("status=%d", status)
	}
	// A rejected/unmatched route must also finish draining within its deadline.
	done := make(chan struct{})
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r); close(done) })
	if status := slowRequest(t, wrapped, "PUT", "/unknown"); status != 404 {
		t.Fatalf("status=%d", status)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unmatched route body drain stuck")
	}
}

func TestBodyDeadlineDoesNotCancelResponseProcessing(t *testing.T) {
	server := httptest.NewServer(withBodyReadTimeout(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		select {
		case <-r.Context().Done():
			w.WriteHeader(408)
		case <-time.After(100 * time.Millisecond):
			w.WriteHeader(200)
		}
	}), 25*time.Millisecond))
	defer server.Close()
	response, err := (&http.Client{Timeout: 2 * time.Second}).Post(server.URL, "text/plain", strings.NewReader("complete"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("body deadline interrupted response processing: %d", response.StatusCode)
	}
}

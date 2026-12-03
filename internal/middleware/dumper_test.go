package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type countingBody struct {
	io.Reader
	read int
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, e := b.Reader.Read(p)
	b.read += n
	return n, e
}
func (*countingBody) Close() error { return nil }

func TestDumperDoesNotReadAheadAndBoundsPreviews(t *testing.T) {
	var logs bytes.Buffer
	body := &countingBody{Reader: strings.NewReader(strings.Repeat("a", 3*debugBodyLimit))}
	r := httptest.NewRequest("POST", "/hooks/test?token=query-secret", nil)
	r.Body = body
	r.Header.Set("Authorization", "Bearer auth-secret")
	r.Header.Set("Cookie", "session=cookie-secret")
	r.Header.Set("X-Custom-Secret", "custom-secret")
	response := strings.Repeat("b", 3*debugBodyLimit)
	handler := Dumper(&logs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body.read != 0 {
			t.Fatal("middleware read ahead of handler")
		}
		// The business limit must apply before any preview is captured.
		r.Body = http.MaxBytesReader(w, r.Body, 32)
		data, err := io.ReadAll(r.Body)
		if len(data) != 32 || err == nil {
			t.Fatalf("limit not enforced: %d %v", len(data), err)
		}
		w.Header().Set("Set-Cookie", "session=response-secret")
		w.WriteHeader(413)
		_, _ = io.WriteString(w, response)
	}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if body.read > 33 || w.Code != 413 || w.Body.String() != response {
		t.Fatal("changed business response or body limit")
	}
	for _, secret := range []string{"auth-secret", "cookie-secret", "custom-secret", "response-secret", "query-secret"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if logs.Len() > debugBodyLimit+2000 || !strings.Contains(logs.String(), "body truncated") {
		t.Fatal("unbounded response logging")
	}
}
func TestDumperOmitsPrivateBodies(t *testing.T) {
	for _, path := range []string{"/custom/admin", "/custom/admin/api/auth/login", "/custom/admin/api/config"} {
		var logs bytes.Buffer
		h := Dumper(&logs, "/custom/admin")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = io.WriteString(w, "response-body-secret")
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", path, strings.NewReader("request-body-secret")))
		if strings.Contains(logs.String(), "body-secret") || !strings.Contains(logs.String(), "OMITTED") {
			t.Fatal("private body logged")
		}
	}
}
func TestDumperPreservesStreaming(t *testing.T) {
	var logs bytes.Buffer
	w := httptest.NewRecorder()
	Dumper(&logs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, "data")
	})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if !w.Flushed || w.Body.String() != "data" {
		t.Fatal("streaming broken")
	}
}

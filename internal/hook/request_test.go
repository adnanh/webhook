package hook

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseHeadersIncludesHostFromRawRequest(t *testing.T) {
	httpReq := httptest.NewRequest(http.MethodGet, "http://example.com:9000/hooks/test", nil)
	httpReq.Header.Set("User-Agent", "curl/7.61.1")

	req := &Request{
		RawRequest: httpReq,
	}
	req.ParseHeaders(httpReq.Header)

	hostArg := Argument{Source: SourceHeader, Name: "Host"}
	got, err := hostArg.Get(req)
	if err != nil {
		t.Fatalf("expected Host header to be retrievable, got error: %v", err)
	}
	if got != "example.com:9000" {
		t.Fatalf("expected Host %q, got %q", "example.com:9000", got)
	}

	lowerHostArg := Argument{Source: SourceHeader, Name: "host"}
	got, err = lowerHostArg.Get(req)
	if err != nil {
		t.Fatalf("expected lowercase host header lookup to succeed, got error: %v", err)
	}
	if got != "example.com:9000" {
		t.Fatalf("expected Host %q, got %q", "example.com:9000", got)
	}

	entireArg := Argument{Source: SourceEntireHeaders}
	entireJSON, err := entireArg.Get(req)
	if err != nil {
		t.Fatalf("entire-headers failed: %v", err)
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(entireJSON), &parsed); err != nil {
		t.Fatalf("failed to unmarshal entire-headers: %v", err)
	}
	if parsed["Host"] != "example.com:9000" {
		t.Fatalf("expected Host in entire-headers %q, got %#v", "example.com:9000", parsed)
	}
	if parsed["User-Agent"] != "curl/7.61.1" {
		t.Fatalf("expected User-Agent in entire-headers %q, got %#v", "curl/7.61.1", parsed)
	}
}

func TestParseHeadersDoesNotOverrideExplicitHost(t *testing.T) {
	httpReq := httptest.NewRequest(http.MethodGet, "http://raw-host.example/hooks/test", nil)
	headers := http.Header{
		"Host": []string{"explicit.example"},
	}

	req := &Request{
		RawRequest: httpReq,
	}
	req.ParseHeaders(headers)

	if req.Headers["Host"] != "explicit.example" {
		t.Fatalf("expected explicit Host header to be preserved, got %#v", req.Headers["Host"])
	}
}

func TestParseHeadersNilRawRequest(t *testing.T) {
	req := &Request{}
	req.ParseHeaders(http.Header{"Accept": []string{"*/*"}})

	if _, ok := req.Headers["Host"]; ok {
		t.Fatalf("did not expect Host header when RawRequest is nil, got %#v", req.Headers["Host"])
	}
	if req.Headers["Accept"] != "*/*" {
		t.Fatalf("expected Accept header %q, got %#v", "*/*", req.Headers["Accept"])
	}
}

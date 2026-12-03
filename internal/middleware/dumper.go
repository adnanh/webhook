package middleware

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
)

const debugBodyLimit = 4096

type debugCapture struct {
	bytes.Buffer
	truncated bool
}

func (c *debugCapture) capture(p []byte) {
	n := min(len(p), debugBodyLimit-c.Len())
	c.Buffer.Write(p[:n])
	c.truncated = c.truncated || n < len(p)
}

type debugBody struct {
	io.ReadCloser
	capture *debugCapture
}

func (b *debugBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.capture.capture(p[:n])
	return n, err
}

// responseDupper captures a bounded preview without delaying streaming responses.
type responseDupper struct {
	http.ResponseWriter
	capture debugCapture
	Status  int
	private bool
}

// Dumper logs bounded previews as the handler consumes the request. Private
// prefixes suppress both bodies; only an allowlist of noncredential headers is
// logged. Queries are omitted because they frequently carry access tokens.
func Dumper(w io.Writer, privatePrefixes ...string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			private := false
			for _, prefix := range privatePrefixes {
				if prefix != "" && (r.URL.Path == prefix || strings.HasPrefix(r.URL.Path, strings.TrimSuffix(prefix, "/")+"/")) {
					private = true
				}
			}
			var request debugCapture
			if !private && r.Body != nil {
				r.Body = &debugBody{ReadCloser: r.Body, capture: &request}
			}
			var buf bytes.Buffer
			rid := GetReqID(r.Context())
			fmt.Fprintf(&buf, "> [%s] %s %s\n", rid, r.Method, r.URL.EscapedPath())
			debugHeaders(&buf, ">", rid, r.Header)
			dup := &responseDupper{ResponseWriter: rw, private: private}
			h.ServeHTTP(dup, r)
			debugPreview(&buf, ">", rid, &request, private)
			status := dup.Status
			if status == 0 {
				status = http.StatusOK
			}
			fmt.Fprintf(&buf, "< [%s] %d %s\n", rid, status, http.StatusText(status))
			debugHeaders(&buf, "<", rid, dup.Header())
			debugPreview(&buf, "<", rid, &dup.capture, private)
			_, _ = w.Write(buf.Bytes())
		})
	}
}

func debugHeaders(buf *bytes.Buffer, direction, rid string, headers http.Header) {
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := "[REDACTED]"
		switch strings.ToLower(key) {
		case "content-type", "content-length", "accept", "accept-encoding", "content-encoding", "connection", "transfer-encoding":
			value = strings.Join(headers[key], ", ")
		}
		fmt.Fprintf(buf, "%s [%s] %s: %q\n", direction, rid, key, value)
	}
}
func debugPreview(buf *bytes.Buffer, direction, rid string, c *debugCapture, private bool) {
	if private {
		fmt.Fprintf(buf, "%s [%s] body: [OMITTED]\n", direction, rid)
		return
	}
	if c.Len() > 0 {
		fmt.Fprintf(buf, "%s [%s] body: %q\n", direction, rid, c.String())
	}
	if c.truncated {
		fmt.Fprintf(buf, "%s [%s] [body truncated at %d bytes]\n", direction, rid, debugBodyLimit)
	}
}
func (r *responseDupper) Write(p []byte) (int, error) {
	if r.Status == 0 {
		r.Status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	if !r.private {
		r.capture.capture(p[:n])
	}
	return n, err
}
func (r *responseDupper) WriteHeader(status int) {
	if r.Status == 0 && status >= 200 {
		r.Status = status
	}
	r.ResponseWriter.WriteHeader(status)
}
func (r *responseDupper) Unwrap() http.ResponseWriter { return r.ResponseWriter }
func (r *responseDupper) Flush() {
	if r.Status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}
func (r *responseDupper) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(r.ResponseWriter).Hijack()
}

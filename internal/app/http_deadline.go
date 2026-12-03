package app

import (
	"errors"
	"flag"
	"net"
	"net/http"
	"time"
)

var readBodyTimeout = flag.Duration("read-body-timeout", 30*time.Second, "普通 HTTP 请求体的读取期限；0 不限制；文件分享上传单独配置")

// Set the deadline before other middleware wraps the server's ResponseWriter.
// Clearing it preserves keep-alive and does not impose a command execution limit.
func bodyReadDeadline(next http.Handler) http.Handler {
	return withBodyReadTimeout(next, *readBodyTimeout)
}

func withBodyReadTimeout(next http.Handler, timeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if timeout > 0 && r.Body != nil && r.Body != http.NoBody {
			controller := http.NewResponseController(w)
			if err := controller.SetReadDeadline(time.Now().Add(timeout)); err == nil {
				defer func() {
					// Close while the deadline still applies: net/http may drain an
					// unread body even when routing or authentication rejected it.
					_ = r.Body.Close()
					_ = controller.SetReadDeadline(time.Time{})
				}()
			}
		}
		next.ServeHTTP(w, r)
	})
}

func bodyReadErrorStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return http.StatusRequestTimeout
	}
	return http.StatusBadRequest
}

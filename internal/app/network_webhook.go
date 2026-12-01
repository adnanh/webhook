//go:build !webhook && !hub

package app

import (
	"context"
	"github.com/xtulnx/webhook/internal/network"
	"net"
	"net/http"
	"strings"
)

func networkWebhookHandler(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		finish, err := serviceExecutions.begin()
		if err != nil {
			http.Error(w, "Service is stopping.", http.StatusServiceUnavailable)
			return
		}
		defer finish()
		prefix := makeBaseURL(hooksURLPrefix) + "/"
		if !strings.HasPrefix(req.URL.Path, prefix) || !network.ValidHookID(strings.TrimPrefix(req.URL.Path, prefix)) {
			http.NotFound(w, req)
			return
		}
		clientIP := net.ParseIP(req.Header.Get(network.ClientIPHeader))
		if clientIP == nil {
			http.Error(w, "invalid network client IP", http.StatusForbidden)
			return
		}
		req = req.WithContext(context.WithValue(req.Context(), networkClientIPKey{}, clientIP.String()))
		handler.ServeHTTP(w, req)
	})
}

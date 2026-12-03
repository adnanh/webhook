package app

import (
	"fmt"
	"log"
	"net/http"

	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/mux"
	"github.com/xtulnx/webhook/internal/middleware"
)

// roleRoutes supplies role-specific routes without coupling the common HTTP
// router to their implementations. Transport authentication remains outside
// the common HTTP access-control middleware.
type roleRoutes struct {
	hasHub                 bool
	registerManagement     func(*mux.Router)
	registerBusiness       func(*mux.Router)
	registerLocalHooks     func(*mux.Router)
	registerHookManagement func(*mux.Router)
	wrapTransport          func(http.Handler) http.Handler
}

func newHTTPHandler(role roleRoutes) http.Handler {
	r := mux.NewRouter()
	r.Use(middleware.RequestID(
		middleware.UseXRequestIDHeaderOption(*useXRequestID),
		middleware.XRequestIDLimitOption(*xRequestIDLimit),
	))
	r.Use(middleware.NewLogger())
	r.Use(chimiddleware.Recoverer)
	r.Use(accessControlMiddleware)
	if *debug {
		r.Use(middleware.Dumper(log.Writer(), makeBaseURL(adminURLPrefix)))
	}

	registerServiceRoutes(r, role.hasHub)
	registerAdminRoutes(r, role.hasHub, role.registerHookManagement)
	if role.registerManagement != nil {
		role.registerManagement(r)
	}
	// Explicit role routes take precedence over the local /hooks/{id} pattern.
	if role.registerBusiness != nil {
		role.registerBusiness(r)
	}
	if role.registerLocalHooks != nil {
		role.registerLocalHooks(r)
	}
	handler := bodyReadDeadline(r)
	if role.wrapTransport != nil {
		return role.wrapTransport(handler)
	}
	return handler
}

func registerServiceRoutes(r *mux.Router, hasHub bool) {
	r.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		for _, responseHeader := range responseHeaders {
			w.Header().Set(responseHeader.Name, responseHeader.Value)
		}
		fmt.Fprint(w, "OK")
	})
	registerStatusRoute(r, hasHub)
}

package app

import (
	"context"
	"net/http"
)

// serviceRole is the assembly boundary between the common service lifecycle
// and role-specific implementations. It deliberately exposes no network types.
// Build-specific factories can supply only the implementations they include.
type serviceRole interface {
	usesLocalHooks() bool
	onlyViaHub() bool
	standalone() func(context.Context) error
	prepare() error
	handler() (http.Handler, error)
	runAgent(context.Context, *http.Server) bool
	close()
}

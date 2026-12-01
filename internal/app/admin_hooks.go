//go:build !hub && !agent

package app

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/xtulnx/webhook/internal/hook"
)

type adminHookMutationRequest struct {
	File      string    `json:"file"`
	CurrentID string    `json:"currentId,omitempty"`
	Hook      hook.Hook `json:"hook"`
}

func registerAdminHookRoutes(r *mux.Router) {
	basePath := currentAdminAuth.basePath
	r.HandleFunc(basePath+"/api/config", adminRequireAuth(adminConfigHandler)).Methods(http.MethodGet)
	r.HandleFunc(basePath+"/api/hooks", adminRequireAuth(adminCreateHookHandler)).Methods(http.MethodPost)
	r.HandleFunc(basePath+"/api/hooks", adminRequireAuth(adminUpdateHookHandler)).Methods(http.MethodPut)
	r.HandleFunc(basePath+"/api/hooks", adminRequireAuth(adminDeleteHookHandler)).Methods(http.MethodDelete)
}

func adminConfigHandler(w http.ResponseWriter, r *http.Request) {
	writeAdminJSON(w, http.StatusOK, hooksStateSnapshot())
}

func adminMutationStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, errAdminReadOnly):
		return http.StatusConflict
	case errors.Is(err, errUnknownHookFile):
		return http.StatusNotFound
	case strings.Contains(err.Error(), "was not found"):
		return http.StatusNotFound
	case strings.Contains(err.Error(), "already defined"):
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}

func adminCreateHookHandler(w http.ResponseWriter, r *http.Request) {
	var req adminHookMutationRequest
	if err := decodeAdminJSON(r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid hook payload")
		return
	}

	if err := upsertHookInFile(req.File, "", req.Hook); err != nil {
		writeAdminError(w, adminMutationStatus(err), err.Error())
		return
	}

	writeAdminJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func adminUpdateHookHandler(w http.ResponseWriter, r *http.Request) {
	var req adminHookMutationRequest
	if err := decodeAdminJSON(r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid hook payload")
		return
	}
	if strings.TrimSpace(req.CurrentID) == "" {
		writeAdminError(w, http.StatusBadRequest, "currentId is required")
		return
	}

	if err := upsertHookInFile(req.File, req.CurrentID, req.Hook); err != nil {
		writeAdminError(w, adminMutationStatus(err), err.Error())
		return
	}

	writeAdminJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func adminDeleteHookHandler(w http.ResponseWriter, r *http.Request) {
	var req adminHookMutationRequest
	if err := decodeAdminJSON(r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid delete payload")
		return
	}
	if strings.TrimSpace(req.File) == "" {
		writeAdminError(w, http.StatusBadRequest, "file is required")
		return
	}
	if strings.TrimSpace(req.CurrentID) == "" {
		writeAdminError(w, http.StatusBadRequest, "currentId is required")
		return
	}

	if err := deleteHookFromFile(req.File, req.CurrentID); err != nil {
		writeAdminError(w, adminMutationStatus(err), err.Error())
		return
	}

	writeAdminJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

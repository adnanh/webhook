package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/mux"
)

var serviceStartedAt = time.Now().UTC()

type serviceStatusHookFile struct {
	Source   string   `json:"source"`
	LoadedAt string   `json:"loadedAt,omitempty"`
	Hooks    []string `json:"hooks"`
}

type serviceStatusHooks struct {
	Count        int                     `json:"count"`
	FileCount    int                     `json:"fileCount"`
	LastLoadedAt string                  `json:"lastLoadedAt,omitempty"`
	LoadErrors   int                     `json:"loadErrors"`
	Files        []serviceStatusHookFile `json:"files"`
}

type serviceStatusWatcher struct {
	Enabled        bool `json:"enabled"`
	DirectoryCount int  `json:"directoryCount"`
}

type serviceStatusResponse struct {
	Status        string               `json:"status"`
	Version       string               `json:"version"`
	StartedAt     string               `json:"startedAt"`
	UptimeSeconds int64                `json:"uptimeSeconds"`
	Hooks         serviceStatusHooks   `json:"hooks"`
	Watcher       serviceStatusWatcher `json:"watcher"`
}

func initStatus() error {
	path := strings.Trim(strings.TrimSpace(*statusURLPrefix), "/")
	if path == "" {
		return errors.New("status-path must not be empty")
	}
	if strings.ContainsAny(path, "{}?#\\") {
		return errors.New("status-path contains unsupported URL characters")
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("status-path contains an invalid URL segment")
		}
	}

	hooksPath := strings.Trim(strings.TrimSpace(*hooksURLPrefix), "/")
	if path == hooksPath || strings.HasPrefix(path, hooksPath+"/") {
		return errors.New("status-path must not be inside urlprefix")
	}
	if *adminEnabled {
		adminPath := strings.Trim(strings.TrimSpace(*adminURLPrefix), "/")
		if path == adminPath || strings.HasPrefix(path, adminPath+"/") || strings.HasPrefix(adminPath, path+"/") {
			return errors.New("status-path must not overlap admin-path")
		}
	}

	*statusURLPrefix = path
	return nil
}

func registerStatusRoute(router *mux.Router, hasHub bool) {
	router.HandleFunc(makeBaseURL(statusURLPrefix), statusHandler(hasHub)).Methods(http.MethodGet, http.MethodHead)
}

func adminStatusHandler(hasHub bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeServiceStatus(w, r, serviceStatusSnapshot(time.Now().UTC(), hasHub))
	}
}

func writeServiceStatus(w http.ResponseWriter, r *http.Request, response interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	if err := encoder.Encode(response); err != nil {
		http.Error(w, "failed to encode service status", http.StatusInternalServerError)
	}
}

func serviceHealth(hooks, failures int, hasHub bool) string {
	if failures != 0 || (hooks == 0 && !hasHub) {
		return "degraded"
	}
	return "ok"
}

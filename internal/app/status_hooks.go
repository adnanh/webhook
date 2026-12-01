//go:build !hub

package app

import (
	"net/http"
	"path/filepath"
	"sort"
	"time"
)

func statusHandler(hasHub bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		loadedHooksMu.RLock()
		count := 0
		for _, path := range hooksFiles {
			count += len(loadedHooksFromFiles[path])
		}
		status := serviceHealth(count, len(hookLoadFailures), hasHub)
		loadedHooksMu.RUnlock()
		writeServiceStatus(w, r, struct {
			Status string `json:"status"`
		}{status})
	}
}

func serviceStatusSnapshot(now time.Time, hasHub bool) serviceStatusResponse {
	loadedHooksMu.RLock()
	files := append([]string(nil), hooksFiles...)
	loaded := cloneLoadedHooksMapLocked()
	metadata := make(map[string]hookLoadMetadata, len(hookLoadMetadataByFile))
	for path, value := range hookLoadMetadataByFile {
		metadata[path] = value
	}
	failureCount := len(hookLoadFailures)
	lastLoaded := lastHooksLoadTime
	loadedHooksMu.RUnlock()

	sort.Slice(files, func(i, j int) bool {
		left, right := filepath.Base(files[i]), filepath.Base(files[j])
		if left == right {
			return files[i] < files[j]
		}
		return left < right
	})

	hookFiles := make([]serviceStatusHookFile, 0, len(files))
	hookCount := 0
	for _, path := range files {
		ids := make([]string, 0, len(loaded[path]))
		for _, currentHook := range loaded[path] {
			ids = append(ids, currentHook.ID)
		}
		sort.Strings(ids)
		hookCount += len(ids)

		fileStatus := serviceStatusHookFile{
			Source: filepath.Base(path),
			Hooks:  ids,
		}
		if value, exists := metadata[path]; exists && !value.LoadedAt.IsZero() {
			fileStatus.LoadedAt = value.LoadedAt.Format(time.RFC3339Nano)
		}
		hookFiles = append(hookFiles, fileStatus)
	}

	result := serviceStatusResponse{
		Status:        serviceHealth(hookCount, failureCount, hasHub),
		Version:       version,
		StartedAt:     serviceStartedAt.Format(time.RFC3339Nano),
		UptimeSeconds: int64(now.Sub(serviceStartedAt).Seconds()),
		Hooks: serviceStatusHooks{
			Count:      hookCount,
			FileCount:  len(hookFiles),
			LoadErrors: failureCount,
			Files:      hookFiles,
		},
		Watcher: serviceStatusWatcher{
			Enabled:        watcher != nil,
			DirectoryCount: len(hooksDirectories),
		},
	}
	if !lastLoaded.IsZero() {
		result.Hooks.LastLoadedAt = lastLoaded.Format(time.RFC3339Nano)
	}
	return result
}

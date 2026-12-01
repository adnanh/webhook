//go:build !hub && !agent

package app

import (
	"path/filepath"
	"testing"
)

func TestLocalHookRuntimeWatcherCleanup(t *testing.T) {
	resetHookSourceTestState(t)
	savedRuntime, savedMethods := *runtimeDirectory, *httpMethods
	defer func() { *runtimeDirectory, *httpMethods = savedRuntime, savedMethods }()
	*runtimeDirectory = ""
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")
	writeHookIDs(t, path, "local")
	hooksFiles = append(hooksFiles, path)
	*hotReload = true
	h := localHookRuntime{required: true}
	if err := h.load(); err != nil {
		t.Fatal(err)
	}
	stop, err := h.start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	active := watcher
	if active == nil {
		t.Fatal("watcher was not started")
	}
	stop()
	if err := active.Add(dir); err == nil {
		t.Fatal("watcher remained open after lifecycle cleanup")
	}
}

//go:build !hub && !agent

package app

import (
	"path/filepath"
	"sync"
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
	// Concurrent and repeated cleanup must wait for the event loop to finish
	// before test cleanup restores globals or another runtime starts.
	var stopped sync.WaitGroup
	for i := 0; i < 4; i++ {
		stopped.Add(1)
		go func() {
			defer stopped.Done()
			stop()
		}()
	}
	stopped.Wait()
	if err := active.Add(dir); err == nil {
		t.Fatal("watcher remained open after lifecycle cleanup")
	}
}

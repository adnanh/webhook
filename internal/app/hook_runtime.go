//go:build !hub

package app

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
)

// full retains explicit Hook sources even when running a Hub. Only the default
// source and the empty-source startup check depend on the role's requirements.
type localHookRuntime struct{ required bool }

func (h localHookRuntime) defaultSources() {
	if len(hooksFiles) == 0 && len(hooksDirectories) == 0 && h.required {
		hooksFiles = append(hooksFiles, "hooks.json")
	}
}

func (localHookRuntime) load() error { return initializeHookSources() }
func (localHookRuntime) reload()     { reloadAllHooks() }

func (h localHookRuntime) start() (func(), error) {
	stopControl, err := startRuntimeControl()
	if err != nil {
		return nil, fmt.Errorf("runtime control: %w", err)
	}
	if !*verbose && !*noPanic && len(hooksDirectories) == 0 && lenLoadedHooks() == 0 && h.required {
		stopControl()
		log.SetOutput(os.Stdout)
		log.Fatalln("couldn't load any hooks from file!\naborting webhook execution since the -verbose flag is set to false.\nIf, for some reason, you want webhook to start without the hooks, either use -verbose flag, or -nopanic")
	}
	stopWatcher := func() {}
	if *hotReload || len(hooksDirectories) != 0 {
		if err := startHookWatcher(); err != nil {
			stopControl()
			log.Fatal("error creating hooks watcher: ", err)
		}
		activeWatcher := watcher
		done := make(chan struct{})
		go func() {
			defer close(done)
			watchForFileChange(activeWatcher)
		}()
		stopWatcher = func() {
			_ = activeWatcher.Close()
			<-done
		}
	}
	*httpMethods = strings.ToUpper(strings.ReplaceAll(*httpMethods, " ", ""))
	var stopOnce sync.Once
	return func() { stopOnce.Do(func() { stopWatcher(); stopControl() }) }, nil
}

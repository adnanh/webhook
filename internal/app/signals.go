//go:build !windows

package app

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func setupSignals(reloadHooks func()) (context.Context, func()) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGUSR1, syscall.SIGHUP)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-reload:
				log.Printf("caught %s signal; reloading hooks", sig)
				if reloadHooks != nil {
					reloadHooks()
				}
			}
		}
	}()
	return ctx, func() { signal.Stop(reload); stop() }
}

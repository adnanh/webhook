//go:build windows

package app

import (
	"context"
	"os"
	"os/signal"
)

func setupSignals() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

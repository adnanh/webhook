//go:build windows

package app

import (
	"context"
	"os"
	"os/signal"
)

func setupSignals(_ func()) (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

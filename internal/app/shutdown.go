package app

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"sync"
	"time"
)

const defaultShutdownTimeout = 30 * time.Second
const shutdownCleanupTimeout = 2 * time.Second

var shutdownTimeout = flag.Duration("shutdown-timeout", defaultShutdownTimeout, "退出时等待 HTTP 请求和在途 Hook 的时长；0 不等待")
var errServiceStopping = errors.New("service is stopping")
var serviceExecutions = newExecutionTracker()

type executionTracker struct {
	mu       sync.Mutex
	stopping bool
	wg       sync.WaitGroup
	once     sync.Once
	done     chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
}

func newExecutionTracker() *executionTracker {
	ctx, cancel := context.WithCancel(context.Background())
	return &executionTracker{ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

func (t *executionTracker) begin() (func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return nil, errServiceStopping
	}
	t.wg.Add(1)
	return t.wg.Done, nil
}

func (t *executionTracker) drain() <-chan struct{} {
	t.mu.Lock()
	t.stopping = true
	t.mu.Unlock()
	t.once.Do(func() { go func() { t.wg.Wait(); close(t.done) }() })
	return t.done
}

// Keep Main alive until both HTTP handlers and accepted commands have drained.
// Network connections stay available during the grace period for in-process
// Agent requests; Main's existing defers close them after this function returns.
func runServiceUntilStopped(ctx context.Context, server *http.Server, serve func() error) {
	served := make(chan error, 1)
	go func() { served <- serve() }()
	select {
	case <-ctx.Done():
		log.Print("shutdown requested; draining HTTP requests and hooks")
	case err := <-served:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("service stopped: %v", err)
		}
	}
	done := serviceExecutions.drain()
	grace, cancel := context.WithTimeout(context.Background(), *shutdownTimeout)
	defer cancel()
	httpDone := make(chan struct{})
	go func() { _ = server.Shutdown(grace); close(httpDone) }()
	select {
	case <-done:
	case <-grace.Done():
	}
	select {
	case <-httpDone:
	case <-grace.Done():
	}
	if grace.Err() != nil {
		log.Print("shutdown grace expired; cancelling commands")
		serviceExecutions.cancel()
		_ = server.Close()
		// Allow command-tree cancellation and temporary-file cleanup to finish.
		timer := time.NewTimer(shutdownCleanupTimeout)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			log.Print("shutdown cleanup timed out")
		}
	}
	serviceExecutions.cancel()
}

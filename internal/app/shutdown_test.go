//go:build !hub

package app

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestExecutionTrackerDrain(t *testing.T) {
	tracker := newExecutionTracker()
	defer tracker.cancel()
	finish, err := tracker.begin()
	if err != nil {
		t.Fatal(err)
	}
	done := tracker.drain()
	if _, err := tracker.begin(); !errors.Is(err, errServiceStopping) {
		t.Fatalf("new execution admitted: %v", err)
	}
	select {
	case <-done:
		t.Fatal("drained before completion")
	default:
	}
	finish()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("drain did not finish")
	}
	if tracker.drain() != done {
		t.Fatal("drain changed its completion channel")
	}
}

func TestExecutionTrackerConcurrentShutdown(t *testing.T) {
	tracker := newExecutionTracker()
	defer tracker.cancel()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if finish, err := tracker.begin(); err == nil {
				finish()
			}
		}()
	}
	done := tracker.drain()
	wg.Wait()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("concurrent drain stuck")
	}
}

//go:build !agent

package app

import (
	"sync"
	"time"
)

const maxAdminLoginSources = 1024

type adminLoginWindow struct {
	until    time.Time
	attempts int
}

// Entries are bounded and expired windows are reclaimed before admitting a new
// source. A full table rejects new sources instead of resetting active limits.
type adminLoginLimiter struct {
	mu      sync.Mutex
	sources map[string]adminLoginWindow
}

func (l *adminLoginLimiter) allow(source string, now time.Time, limit int) bool {
	if limit == 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sources == nil {
		l.sources = make(map[string]adminLoginWindow)
	}
	w, exists := l.sources[source]
	if !exists && len(l.sources) >= maxAdminLoginSources {
		for key, entry := range l.sources {
			if !now.Before(entry.until) {
				delete(l.sources, key)
			}
		}
		if len(l.sources) >= maxAdminLoginSources {
			return false
		}
	}
	if !now.Before(w.until) {
		w = adminLoginWindow{until: now.Add(time.Minute)}
	}
	if w.attempts >= limit {
		return false
	}
	w.attempts++
	l.sources[source] = w
	return true
}

//go:build !agent

package app

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

const maxAdminSessions = 4096

// Sessions are process-local: restart invalidates every token, including tokens
// issued before revocation was implemented. Only random session IDs are stored.
type adminSecurityState struct {
	mu        sync.Mutex
	sessions  map[string]int64
	usedCodes map[int64]string
}

func (a *adminAuthConfig) consumeTOTP(code string, now time.Time) bool {
	a.security.mu.Lock()
	defer a.security.mu.Unlock()
	if !verifyTOTP(a.totpSecret, code, now) {
		return false
	}
	counter := now.Unix() / 30
	if a.security.usedCodes == nil {
		a.security.usedCodes = make(map[int64]string)
	}
	for step := range a.security.usedCodes {
		if step < counter-1 {
			delete(a.security.usedCodes, step)
		}
	}
	code = strings.TrimSpace(code)
	// Remember the matched timestep, including adjacent windows. Remember the
	// code as well so a rare collision across accepted steps cannot replay it.
	for _, used := range a.security.usedCodes {
		if used == code {
			return false
		}
	}
	for step := counter - 1; step <= counter+1; step++ {
		if step >= 0 && hotpCode(a.totpSecret, uint64(step), 6) == code {
			if _, used := a.security.usedCodes[step]; used {
				return false
			}
			a.security.usedCodes[step] = code
			return true
		}
	}
	return false
}

func (a *adminAuthConfig) createSession(now time.Time) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	a.security.mu.Lock()
	defer a.security.mu.Unlock()
	if a.security.sessions == nil {
		a.security.sessions = make(map[string]int64)
	}
	for id, expiry := range a.security.sessions {
		if expiry <= now.Unix() {
			delete(a.security.sessions, id)
		}
	}
	if len(a.security.sessions) >= maxAdminSessions {
		return "", errors.New("admin session capacity reached")
	}
	a.security.sessions[id] = now.Add(a.sessionTTL).Unix()
	return id, nil
}
func (a *adminAuthConfig) sessionActive(id string, now time.Time) bool {
	a.security.mu.Lock()
	defer a.security.mu.Unlock()
	return id != "" && a.security.sessions[id] > now.Unix()
}
func (a *adminAuthConfig) revokeSession(id string) {
	a.security.mu.Lock()
	defer a.security.mu.Unlock()
	delete(a.security.sessions, id)
}

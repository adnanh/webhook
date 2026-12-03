//go:build !hub && !agent

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminTOTPConsumedOnceConcurrently(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	now := time.Unix(1700000000, 0)
	code := hotpCode(currentAdminAuth.totpSecret, uint64(now.Unix()/30), 6)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if currentAdminAuth.consumeTOTP(code, now) {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted=%d", accepted.Load())
	}
	if currentAdminAuth.consumeTOTP(code, now.Add(30*time.Second)) {
		t.Fatal("replayed in adjacent window")
	}
	next := hotpCode(currentAdminAuth.totpSecret, uint64(now.Unix()/30+1), 6)
	if !currentAdminAuth.consumeTOTP(next, now.Add(30*time.Second)) {
		t.Fatal("fresh step rejected")
	}
}

func TestAdminLoginRejectsReplayedCode(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	code := hotpCode(currentAdminAuth.totpSecret, uint64(time.Now().Unix()/30), 6)
	var cookie *http.Cookie
	for attempt, status := range []int{200, 401} {
		w := httptest.NewRecorder()
		adminLoginHandler(w, httptest.NewRequest("POST", "/admin/api/auth/login", strings.NewReader(`{"code":"`+code+`"}`)))
		if w.Code != status {
			t.Fatalf("attempt %d status=%d", attempt, w.Code)
		}
		if attempt == 0 {
			cookie = w.Result().Cookies()[0]
		}
	}
	r := httptest.NewRequest("GET", "/admin/api/config", nil)
	r.AddCookie(cookie)
	if err := authenticateAdminRequest(r); err != nil {
		t.Fatal("original session rejected", err)
	}
}

func TestAdminLogoutRevokesOnlyCurrentSession(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	now := time.Now()
	first, err := signAdminJWT(now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := signAdminJWT(now)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("sessions share an ID")
	}
	r := httptest.NewRequest("POST", "/admin/api/auth/logout", nil)
	r.AddCookie(&http.Cookie{Name: adminTokenCookieName, Value: first})
	w := httptest.NewRecorder()
	adminLogoutHandler(w, r)
	if w.Code != 200 || w.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("logout failed")
	}
	for _, bearer := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/admin/api/status", nil)
		if bearer {
			r.Header.Set("Authorization", "Bearer "+first)
		} else {
			r.AddCookie(&http.Cookie{Name: adminTokenCookieName, Value: first})
		}
		if err := authenticateAdminRequest(r); err == nil {
			t.Fatal("revoked token accepted")
		}
	}
	if _, err := parseAdminJWT(second, now); err != nil {
		t.Fatal("unrelated session revoked", err)
	}
	currentAdminAuth = &adminAuthConfig{jwtSecret: currentAdminAuth.jwtSecret, sessionTTL: currentAdminAuth.sessionTTL}
	if _, err := parseAdminJWT(second, now); err == nil {
		t.Fatal("session survived restart")
	}
}

func TestAdminSessionCapacityReclaimsExpiredEntries(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	now := time.Unix(1700000000, 0)
	for i := 0; i < maxAdminSessions; i++ {
		if _, err := currentAdminAuth.createSession(now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := currentAdminAuth.createSession(now); err == nil {
		t.Fatal("capacity bypassed")
	}
	if _, err := currentAdminAuth.createSession(now.Add(currentAdminAuth.sessionTTL)); err != nil {
		t.Fatal("expired entries not reclaimed", err)
	}
	if len(currentAdminAuth.security.sessions) != 1 {
		t.Fatal("expired entries retained")
	}
}

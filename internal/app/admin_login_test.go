//go:build !hub && !agent

package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminLoginLimiter(t *testing.T) {
	var limiter adminLoginLimiter
	now := time.Now()
	var accepted int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if limiter.allow("client", now, 10) {
				atomic.AddInt32(&accepted, 1)
			}
		}()
	}
	wg.Wait()
	if accepted != 10 {
		t.Fatalf("accepted=%d", accepted)
	}
	if !limiter.allow("other", now, 10) {
		t.Fatal("independent client blocked")
	}
	if !limiter.allow("client", now.Add(time.Minute), 10) {
		t.Fatal("expired window did not reset")
	}
	if !limiter.allow("client", now, 0) {
		t.Fatal("disabled limiter blocked client")
	}
}

func TestAdminLoginLimiterBoundedSources(t *testing.T) {
	var limiter adminLoginLimiter
	now := time.Now()
	for i := 0; i < maxAdminLoginSources; i++ {
		if !limiter.allow(fmt.Sprint(i), now, 1) {
			t.Fatal("premature capacity rejection")
		}
	}
	if limiter.allow("overflow", now, 1) || limiter.allow("0", now, 1) {
		t.Fatal("capacity or active window bypassed")
	}
	if len(limiter.sources) != maxAdminLoginSources {
		t.Fatal("unbounded source table")
	}
	if !limiter.allow("overflow", now.Add(time.Minute), 1) || len(limiter.sources) != 1 {
		t.Fatal("expired entries not reclaimed")
	}
}

func TestAdminLoginSourceAndPayloadLimits(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	savedLimit, savedHeader, savedProxies := *adminLoginLimit, *realIPHeader, parsedTrustedProxies
	t.Cleanup(func() { *adminLoginLimit, *realIPHeader, parsedTrustedProxies = savedLimit, savedHeader, savedProxies })
	*adminLoginLimit = 1
	*realIPHeader = "X-Real-IP"
	parsedTrustedProxies = nil
	call := func(address, claimed, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/admin/api/auth/login", strings.NewReader(body))
		req.RemoteAddr = address
		req.Header.Set("X-Real-IP", claimed)
		w := httptest.NewRecorder()
		adminLoginHandler(w, req)
		return w
	}
	if w := call("192.0.2.1:1000", "203.0.113.1", `{`); w.Code != 400 {
		t.Fatalf("status=%d", w.Code)
	}
	// Neither source ports nor headers from an untrusted peer create new limits.
	if w := call("192.0.2.1:2000", "203.0.113.2", `{`); w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("status=%d headers=%v", w.Code, w.Header())
	}
	var err error
	parsedTrustedProxies, err = parseIPNetworks("127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if w := call("127.0.0.1:1000", "203.0.113.1", `{`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call("127.0.0.1:1000", "203.0.113.2", `{`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	*adminLoginLimit = 0
	code := hotpCode(currentAdminAuth.totpSecret, uint64(time.Now().Unix()/30), 6)
	valid := `{"code":"` + code + `"}`
	for _, body := range []string{strings.Repeat(" ", 4097), valid + strings.Repeat(" ", 4097)} {
		if w := call("192.0.2.3:1000", "", body); w.Code != 413 {
			t.Fatalf("oversized status=%d", w.Code)
		}
	}
	if w := call("192.0.2.3:1000", "", valid+`{}`); w.Code != 400 {
		t.Fatalf("trailing JSON status=%d", w.Code)
	}
	if w := call("192.0.2.3:1000", "", valid); w.Code != 200 {
		t.Fatalf("valid login status=%d", w.Code)
	}
}

func TestAdminSecureCookies(t *testing.T) {
	restore := setupAdminTestState(t)
	defer restore()
	saved := *adminCookieSecure
	t.Cleanup(func() { *adminCookieSecure = saved })
	for _, tls := range []bool{false, true} {
		for _, forced := range []bool{false, true} {
			*secure, *adminCookieSecure = tls, forced
			for _, logout := range []bool{false, true} {
				w := httptest.NewRecorder()
				if logout {
					clearAdminTokenCookie(w)
				} else {
					setAdminTokenCookie(w, "test-token")
				}
				cookies := w.Result().Cookies()
				if len(cookies) != 1 || cookies[0].Secure != (tls || forced) || !cookies[0].HttpOnly || cookies[0].Path != "/admin" || cookies[0].SameSite != http.SameSiteStrictMode {
					t.Fatalf("tls=%v forced=%v logout=%v: %v", tls, forced, logout, cookies)
				}
			}
		}
	}
}

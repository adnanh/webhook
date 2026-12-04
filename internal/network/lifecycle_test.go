//go:build !agent

package network

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type lifecycleAgent struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	link   string
}

func startLifecycleShare(t *testing.T, serverURL, token, linkID string, mixed bool) *lifecycleAgent {
	t.Helper()
	cfg := &AgentConfig{ID: "shared", Token: token, Server: serverURL,
		Services: []Service{{Name: "files", InProcess: true}}}
	if mixed {
		cfg.Services = append(cfg.Services, Service{Name: "tcp", Target: "127.0.0.1:1"})
	}
	if err := ValidateAgent(cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &lifecycleAgent{cancel: cancel, done: make(chan struct{})}
	t.Cleanup(func() { a.stop(t) })
	ready := make(chan string, 1)
	expiry := time.Now().Add(time.Hour)
	go func() {
		defer close(a.done)
		a.err = RunAgent(ctx, cfg, AgentOptions{
			Temporary: true, ExpiresAt: &expiry, ShareNames: []string{"pkg"}, ShareLinkID: &linkID,
			Handlers: map[string]http.Handler{"files": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "shared")
			})},
			OnShareReady: func(links []string) { ready <- links[0] },
		})
	}()
	select {
	case a.link = <-ready:
	case <-a.done:
		t.Fatalf("share could not register: %v", a.err)
	case <-time.After(5 * time.Second):
		t.Fatal("share registration timed out")
	}
	return a
}

func (a *lifecycleAgent) stop(t *testing.T) {
	t.Helper()
	a.cancel()
	select {
	case <-a.done:
		if a.err != nil {
			t.Errorf("agent stopped with error: %v", a.err)
		}
	case <-time.After(4 * time.Second):
		t.Error("agent did not stop within the bounded shutdown period")
	}
}

func lifecycleHub(t *testing.T) (*Hub, string, string) {
	t.Helper()
	token := strings.Repeat("l", 64)
	h := NewHub(validatedHubConfig(t, &HubConfig{Nodes: []NodePolicy{
		{ID: "shared", Token: token, Services: []string{"files", "tcp"}, AllowShareLinks: true},
	}}))
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	t.Cleanup(h.Close)
	return h, "ws" + strings.TrimPrefix(server.URL, "http"), token
}

func TestAgentStopReleasesShareRegistration(t *testing.T) {
	for _, test := range []struct {
		name, id string
		mixed    bool
	}{{"named", "release", false}, {"empty", "", false}, {"mixed services", "release", true}} {
		t.Run(test.name, func(t *testing.T) {
			h, server, token := lifecycleHub(t)
			for i := 0; i < 3; i++ {
				a := startLifecycleShare(t, server, token, test.id, test.mixed)
				a.stop(t)
				h.mu.Lock()
				reserved := len(h.shares["shared"])
				control := h.controls["shared"]
				h.mu.Unlock()
				if reserved != 0 || control != nil {
					t.Fatalf("stop returned before unregister: reservations=%d control=%v", reserved, control != nil)
				}
			}
		})
	}
}

func TestAgentStopPreservesOtherShareRegistration(t *testing.T) {
	h, server, token := lifecycleHub(t)
	other := startLifecycleShare(t, server, token, "office", false)
	a := startLifecycleShare(t, server, token, "release", false)
	a.stop(t)
	startLifecycleShare(t, server, token, "release", false)
	h.mu.Lock()
	count := len(h.shares["shared"])
	h.mu.Unlock()
	if count != 2 {
		t.Fatalf("unregister changed unrelated reservations: %d", count)
	}
	client := &http.Client{Timeout: time.Second}
	response, err := client.Get(other.link)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("other share stopped serving: %d", response.StatusCode)
	}
}

func waitLifecycleControl(t *testing.T, h *Hub, node string) *controlConn {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		h.mu.Lock()
		control := h.controls[node]
		h.mu.Unlock()
		if control != nil {
			return control
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("control did not register")
	return nil
}

func rawLifecycleControl(t *testing.T, server, token string) *websocket.Conn {
	t.Helper()
	a, err := newAgent(validatedAgentConfig(t, &AgentConfig{ID: "shared", Server: server, Token: token}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := a.openWebSocket(ctx, ControlPath, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.WriteJSON(controlMessage{Type: "register", Session: a.controlID, Services: []string{"files"}}); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestUnregisterCancelsPendingTargetImmediately(t *testing.T) {
	h, server, token := lifecycleHub(t)
	conn := rawLifecycleControl(t, server, token)
	waitLifecycleControl(t, h, "shared")
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	go func() {
		pipe, err := h.openPipe(ctx, "shared", "files", maxHops)
		if pipe != nil {
			_ = pipe.Close()
		}
		done <- err
	}()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var message controlMessage
	if err := conn.ReadJSON(&message); err != nil || message.Type != "open" {
		t.Fatalf("expected pending open: %+v, %v", message, err)
	}
	if err := conn.WriteJSON(controlMessage{Type: "unregister"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.ReadJSON(&message); err != nil || message.Type != "unregistered" {
		t.Fatalf("expected unregister acknowledgement: %+v, %v", message, err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("pending target unexpectedly connected")
		}
	case <-time.After(time.Second):
		t.Fatal("unregister left the pending dial waiting for openTimeout")
	}
	if h.Status().ActiveSessions != 0 {
		t.Fatal("acknowledgement preceded session release")
	}
}

func TestHubCloseNotifiesPeersAndClearsReservations(t *testing.T) {
	h, server, token := lifecycleHub(t)
	startLifecycleShare(t, server, token, "release", false)
	conn := rawLifecycleControl(t, server, token)
	waitLifecycleControl(t, h, "shared")
	h.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := conn.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("hub did not notify a deliberate shutdown: %v", err)
	}
	h.mu.Lock()
	remaining := len(h.controls) + len(h.shares) + len(h.sessions)
	h.mu.Unlock()
	if remaining != 0 || h.Status().Nodes[0].Status != "offline" {
		t.Fatal("hub shutdown retained registrations, sessions or online state")
	}
	h.Close()
}

func TestStaleUnregisterPreservesReplacement(t *testing.T) {
	now := time.Now()
	h := &Hub{shares: map[string][]*shareRegistration{}, states: map[string]NodeStatus{}}
	newControl := func(key string) *controlConn {
		id := "release"
		return &controlConn{shareKey: []byte(strings.Repeat(key, 32)), shareIDs: map[string]bool{id: true},
			shareLinkID: &id, shareExpiry: now.Add(time.Hour)}
	}
	old := newControl("a")
	if !h.registerShareLocked("shared", old, now) {
		t.Fatal("initial registration failed")
	}
	replacement := newControl("a")
	if !h.registerShareLocked("shared", replacement, now) {
		t.Fatal("reconnect failed")
	}
	h.detachControlLocked("shared", old, true)
	if len(h.shares["shared"]) != 1 || !h.controlActiveLocked("shared", replacement) {
		t.Fatal("old connection removed the replacement reservation")
	}
	h.detachControlLocked("shared", replacement, true)
	if !h.registerShareLocked("shared", newControl("b"), now) {
		t.Fatal("released ID was not immediately reusable")
	}
}

func TestUnregisterReleasesStreamsOpenedBeforeRegistration(t *testing.T) {
	control := &controlConn{identity: "process"}
	owned := &pendingSession{sourceID: "node", sourceIdentity: "process", closed: make(chan struct{})}
	other := &pendingSession{sourceID: "node", sourceIdentity: "other", closed: make(chan struct{})}
	h := &Hub{controls: map[string]*controlConn{"node": control}, states: map[string]NodeStatus{},
		sessions: map[string]*pendingSession{"owned": owned, "other": other}}
	h.detachControlLocked("node", control, true)
	if len(h.sessions) != 1 || h.sessions["other"] != other {
		t.Fatal("early stream cleanup did not respect process ownership")
	}
	select {
	case <-owned.closed:
	default:
		t.Fatal("early pending stream did not wake on unregister")
	}
	// A deferred cleanup from an old control must not remove an early stream
	// belonging to the same process's replacement connection.
	h.controls["node"] = &controlConn{identity: "process"}
	h.sessions["owned"] = owned
	h.detachControlLocked("node", control, true)
	if h.sessions["owned"] != owned {
		t.Fatal("old connection removed a replacement's early stream")
	}
}

func TestForwardSessionsReleasedWhenEitherPeerStops(t *testing.T) {
	for _, stop := range []string{"source", "target", "hub"} {
		t.Run(stop, func(t *testing.T) {
			token := strings.Repeat("f", 64)
			h := NewHub(validatedHubConfig(t, &HubConfig{MaxSessions: 1, Nodes: []NodePolicy{
				{ID: "source", Token: token, Allow: []string{"target/echo"}},
				{ID: "target", Token: token, Services: []string{"echo"}},
			}}))
			server := httptest.NewServer(h)
			t.Cleanup(server.Close)
			t.Cleanup(h.Close)
			address := "ws" + strings.TrimPrefix(server.URL, "http")
			echo, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = echo.Close() })
			remoteClosed := make(chan struct{})
			go func() {
				conn, err := echo.Accept()
				if err == nil {
					_, _ = io.Copy(conn, conn)
					_ = conn.Close()
				}
				close(remoteClosed)
			}()
			reservation, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			entry := reservation.Addr().String()
			_ = reservation.Close()
			start := func(cfg *AgentConfig) *lifecycleAgent {
				cfg.Server, cfg.Token = address, token
				if err := ValidateAgent(cfg); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				a := &lifecycleAgent{cancel: cancel, done: make(chan struct{})}
				go func() { a.err = RunAgent(ctx, cfg); close(a.done) }()
				t.Cleanup(func() { a.stop(t) })
				waitLifecycleControl(t, h, cfg.ID)
				return a
			}
			target := start(&AgentConfig{ID: "target", Services: []Service{{Name: "echo", Target: echo.Addr().String()}}})
			source := start(&AgentConfig{ID: "source", Forwards: []Forward{{Listen: entry, To: "target/echo"}}})
			client, err := net.DialTimeout("tcp", entry, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := client.Write([]byte("ok")); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(client, make([]byte, 2)); err != nil {
				t.Fatal(err)
			}
			switch stop {
			case "source":
				source.stop(t)
			case "target":
				target.stop(t)
			case "hub":
				h.Close()
			}
			if h.Status().ActiveSessions != 0 {
				t.Fatal("stop left forwarding capacity reserved")
			}
			_ = client.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := client.Read(make([]byte, 1)); err == nil {
				t.Fatal("other peer did not close the data stream")
			} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatal("data stream waited for heartbeat expiry")
			}
			select {
			case <-remoteClosed:
			case <-time.After(time.Second):
				t.Fatal("target connection remained open")
			}
		})
	}
}

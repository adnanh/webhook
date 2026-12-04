//go:build !agent

package network

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentUnregisterTimeoutIsBounded(t *testing.T) {
	token := strings.Repeat("s", 64)
	key := validatedAgentConfig(t, &AgentConfig{ID: "node", Token: token, Server: "ws://127.0.0.1"}).AuthenticationKey()
	registered := make(chan struct{})
	unregister := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce, _ := base64.RawURLEncoding.DecodeString(r.Header.Get(nonceHeader))
		proof := http.Header{}
		proof.Set(proofHeader, requestProof(key, "webhook-network-hub-proof-v1", nonce, r))
		conn, err := upgrader.Upgrade(w, r, proof)
		if err != nil {
			return
		}
		defer conn.Close()
		var message controlMessage
		if conn.ReadJSON(&message) != nil || message.Type != "register" {
			return
		}
		close(registered)
		if conn.ReadJSON(&message) != nil || message.Type != "unregister" {
			return
		}
		close(unregister)
		// Keep the socket open without acknowledging, as an unresponsive hub.
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	cfg := validatedAgentConfig(t, &AgentConfig{ID: "node", Token: token, Server: "ws" + strings.TrimPrefix(server.URL, "http")})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunAgent(ctx, cfg) }()
	select {
	case <-registered:
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not register")
	}
	started := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cancelled agent returned error: %v", err)
		}
	case <-time.After(controlShutdownTimeout + time.Second):
		t.Fatal("unresponsive hub blocked agent shutdown")
	}
	select {
	case <-unregister:
	default:
		t.Fatal("agent did not notify its peer")
	}
	if time.Since(started) < controlShutdownTimeout/2 {
		t.Fatal("agent did not allow time for the acknowledgement")
	}
}

func TestUDPSessionsReleasedWhenEitherPeerStops(t *testing.T) {
	for _, stop := range []string{"source", "target", "hub"} {
		t.Run(stop, func(t *testing.T) {
			token := strings.Repeat("u", 64)
			h := NewHub(validatedHubConfig(t, &HubConfig{MaxSessions: 1, Nodes: []NodePolicy{
				{ID: "source", Token: token, Allow: []string{"target/echo"}},
				{ID: "target", Token: token, Services: []string{"echo"}},
			}}))
			server := httptest.NewServer(h)
			t.Cleanup(server.Close)
			t.Cleanup(h.Close)
			echo, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = echo.Close() })
			go func() {
				buf := make([]byte, 32)
				for {
					n, peer, err := echo.ReadFrom(buf)
					if err != nil {
						return
					}
					_, _ = echo.WriteTo(buf[:n], peer)
				}
			}()
			reservation, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			entry := reservation.LocalAddr().String()
			_ = reservation.Close()
			start := func(cfg *AgentConfig) *lifecycleAgent {
				cfg.Server, cfg.Token = "ws"+strings.TrimPrefix(server.URL, "http"), token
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
			target := start(&AgentConfig{ID: "target", Services: []Service{{Name: "echo", Target: echo.LocalAddr().String(), Protocol: "udp"}}})
			source := start(&AgentConfig{ID: "source", Forwards: []Forward{{Listen: entry, To: "target/echo", Protocol: "udp"}}})
			client, err := net.Dial("udp", entry)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := client.Write([]byte("ping")); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Read(make([]byte, 32)); err != nil {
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
				t.Fatal("stop left UDP forwarding capacity reserved")
			}
			if stop == "source" {
				rebound, err := net.ListenPacket("udp", entry)
				if err != nil {
					t.Fatalf("UDP listener was not released: %v", err)
				}
				_ = rebound.Close()
			}
		})
	}
}

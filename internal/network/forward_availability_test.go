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
)

func TestAgentForwardListensWithoutDestination(t *testing.T) {
	for _, test := range []struct {
		name string
		to   string
	}{
		{"offline node", "target/web"},
		{"unknown node", "unknown/web"},
		{"unknown service", "target/unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			token := strings.Repeat("a", 64)
			hub := NewHub(validatedHubConfig(t, &HubConfig{Nodes: []NodePolicy{
				{ID: "proxy", Token: token, Allow: []string{"target/web"}},
				{ID: "target", Token: token, Services: []string{"web"}},
			}}))
			defer hub.Close()
			server := httptest.NewServer(hub)
			defer server.Close()
			serverURL := "ws" + strings.TrimPrefix(server.URL, "http")
			address := startPublicForward(t, serverURL, token, test.to)

			// Each failed request must leave the listener available for the next one.
			for i := 0; i < 2; i++ {
				conn := dialForward(t, address)
				_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
				_, err := conn.Read(make([]byte, 1))
				_ = conn.Close()
				if err == nil {
					t.Fatal("unavailable destination returned data")
				}
				if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
					t.Fatalf("unavailable destination did not close connection: %v", err)
				}
			}
			if test.to != "target/web" {
				return
			}

			// A destination that joins later must work through the existing listener.
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			cfg := validatedAgentConfig(t, &AgentConfig{
				ID: "target", Token: token, Server: serverURL,
				Services: []Service{{Name: "web", InProcess: true}},
			})
			go func() {
				done <- RunAgent(ctx, cfg, AgentOptions{Handlers: map[string]http.Handler{
					"web": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						_, _ = io.WriteString(w, "ready")
					}),
				}})
			}()
			t.Cleanup(func() { stopForwardAgent(t, cancel, done) })
			client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			defer client.CloseIdleConnections()
			for deadline := time.Now().Add(5 * time.Second); ; {
				response, err := client.Get("http://" + address)
				if err == nil {
					body, readErr := io.ReadAll(response.Body)
					_ = response.Body.Close()
					if readErr == nil && response.StatusCode == http.StatusOK && string(body) == "ready" {
						break
					}
				}
				if time.Now().After(deadline) {
					t.Fatalf("forward did not recover after destination joined: %v", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func startPublicForward(t *testing.T, serverURL, token, destination string) string {
	t.Helper()
	reservation, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := reservation.Addr().String()
	_, port, _ := net.SplitHostPort(listen)
	_ = reservation.Close()
	cfg := validatedAgentConfig(t, &AgentConfig{
		ID: "proxy", Token: token, Server: serverURL, AllowPublicListen: true,
		Forwards: []Forward{{Listen: listen, To: destination}},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunAgent(ctx, cfg) }()
	t.Cleanup(func() { stopForwardAgent(t, cancel, done) })
	return net.JoinHostPort("127.0.0.1", port)
}

func stopForwardAgent(t *testing.T, cancel context.CancelFunc, done <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("agent stopped: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("agent did not stop")
	}
}

func dialForward(t *testing.T, address string) net.Conn {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("forward is not listening: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

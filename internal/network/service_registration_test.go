//go:build !agent

package network

import (
	"context"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestServiceMismatchKeepsControlConnected(t *testing.T) {
	for _, test := range []struct {
		name       string
		authorized []string
		advertised []string
		udp        []string
		want       []string
		wantUDP    bool
	}{
		{"mixed", []string{"echo", "missing"}, []string{"echo", "extra"}, nil, []string{"echo"}, false},
		{"udp", []string{"echo", "missing"}, []string{"echo", "extra"}, []string{"echo", "extra"}, []string{"echo"}, true},
		{"no overlap", []string{"missing"}, []string{"extra", "webhook"}, []string{"extra"}, []string{}, false},
		{"no authorization", nil, []string{"extra"}, []string{"extra"}, []string{}, false},
		{"no advertisement", []string{"missing"}, nil, nil, []string{}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			token := strings.Repeat("a", 64)
			hub := NewHub(validatedHubConfig(t, &HubConfig{Nodes: []NodePolicy{{ID: "node", Token: token, Services: test.authorized}}}))
			defer hub.Close()
			server := httptest.NewServer(hub)
			defer server.Close()
			agent, err := newAgent(validatedAgentConfig(t, &AgentConfig{
				ID: "node", Token: token, Server: "ws" + strings.TrimPrefix(server.URL, "http"),
			}))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := agent.openWebSocket(ctx, ControlPath, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.WriteJSON(controlMessage{Type: "register", Services: test.advertised, UDPServices: test.udp}); err != nil {
				t.Fatal(err)
			}
			pong := make(chan struct{}, 1)
			conn.SetPongHandler(func(string) error { pong <- struct{}{}; return nil })
			done := make(chan error, 1)
			go func() { _, _, err := conn.ReadMessage(); done <- err }()
			defer func() { _ = conn.Close(); <-done }()
			// A pong proves the Hub processed registration and still reads this connection.
			for i := 0; i < 2; i++ {
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				select {
				case <-pong:
				case err := <-done:
					done <- err
					t.Fatalf("registration disconnected: %v", err)
				case <-ctx.Done():
					t.Fatal("Hub did not respond after service mismatch")
				}
				node := hub.Status().Nodes[0]
				if node.Status != "online" || !reflect.DeepEqual(node.Services, test.want) {
					t.Fatalf("node status = %+v; want online with services %v", node, test.want)
				}
				hub.mu.Lock()
				udp := hub.controls["node"].udpServices
				udpAllowed, extraAllowed := udp["echo"], udp["extra"]
				hub.mu.Unlock()
				if udpAllowed != test.wantUDP || extraAllowed {
					t.Fatalf("UDP services: echo=%v extra=%v", udpAllowed, extraAllowed)
				}
				// Ignoring an unapproved service must not grant access to it.
				ws, err := agent.openWebSocket(ctx, DataPath, "source", "node/extra", "")
				if ws != nil {
					_ = ws.Close()
				}
				if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
					t.Fatalf("unapproved service access = %v; want HTTP 403", err)
				}
			}
		})
	}
}

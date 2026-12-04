//go:build !hub && !agent

package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestConfigAdminShutdownPreservesActiveRequest(t *testing.T) {
	connections := &configAdminConnections{}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	defer finish()
	server := &http.Server{ConnState: connections.state, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			_, _ = io.WriteString(w, "saved")
		case <-r.Context().Done():
		}
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() { defer close(served); _ = server.Serve(ln) }()
	defer func() { _ = server.Close(); <-served }()
	result := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Get("http://" + ln.Addr().String())
		if err == nil {
			defer response.Body.Close()
			var data []byte
			data, err = io.ReadAll(response.Body)
			if err == nil && (response.StatusCode != http.StatusOK || string(data) != "saved") {
				err = io.ErrUnexpectedEOF
			}
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not enter handler")
	}
	preconnect, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer preconnect.Close()
	connections.closeNew()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	shutdown := make(chan error, 1)
	go func() { shutdown <- server.Shutdown(ctx) }()
	select {
	case err := <-shutdown:
		t.Fatalf("shutdown did not wait for the active request: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	finish()
	if err := <-result; err != nil {
		t.Fatalf("active request interrupted: %v", err)
	}
	if err := <-shutdown; err != nil {
		t.Fatalf("preconnect blocked shutdown: %v", err)
	}
}

//go:build !agent

package network

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAuthenticationReplayAndFreshness(t *testing.T) {
	token := strings.Repeat("a", 64)
	key := sha256.Sum256([]byte(token))
	hub := NewHub(validatedHubConfig(t, &HubConfig{Nodes: []NodePolicy{{ID: "node", Token: token}}}))
	defer hub.Close()
	nonce, _ := newNonce()
	request := func(nonce []byte) *http.Request {
		r := httptest.NewRequest("GET", ControlPath, nil)
		r.Header.Set(nodeHeader, "node")
		r.Header.Set(nonceHeader, base64.RawURLEncoding.EncodeToString(nonce))
		r.Header.Set("Authorization", "Network-HMAC "+connectionProof(key, "webhook-network-agent-proof-v1", nonce, "node", ControlPath, "", "", ""))
		return r
	}
	if _, ok := hub.authenticate(request(nonce), nonce); !ok {
		t.Fatal("fresh proof rejected")
	}
	if _, ok := hub.authenticate(request(nonce), nonce); ok {
		t.Fatal("replayed proof accepted")
	}
	for _, offset := range []int64{-120, 120} {
		n, _ := newNonce()
		binary.BigEndian.PutUint64(n[:8], uint64(time.Now().Unix()+offset))
		if _, ok := hub.authenticate(request(n), n); ok {
			t.Fatal("expired/future proof accepted")
		}
	}
}

func TestUntrustedTLSHubReceivesNoCredentials(t *testing.T) {
	requests := make(chan bool, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests <- true }))
	defer server.Close()
	a, err := newAgent(validatedAgentConfig(t, &AgentConfig{Server: "wss" + strings.TrimPrefix(server.URL, "https"), ID: "node", Token: strings.Repeat("a", 64), MaxConnections: 1, AllowInsecureWS: true}))
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := a.openWebSocket(context.Background(), ControlPath, "", "", ""); err == nil {
		conn.Close()
		t.Fatal("untrusted TLS accepted")
	}
	select {
	case <-requests:
		t.Fatal("credentials sent before TLS identity verification")
	default:
	}
}

func TestInsecureWSHostAliasConnection(t *testing.T) {
	token := strings.Repeat("a", 64)
	hub := NewHub(validatedHubConfig(t, &HubConfig{Nodes: []NodePolicy{{ID: "node", Token: token}}}))
	defer hub.Close()
	server := httptest.NewServer(hub)
	defer server.Close()
	a, err := newAgent(validatedAgentConfig(t, &AgentConfig{
		Server: "ws://host.docker.internal:9000", ID: "node", Token: token, AllowInsecureWS: true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	// Resolve the Docker host alias locally without requiring Docker or external DNS.
	a.dialer.Proxy = nil
	a.dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "host.docker.internal:9000" {
			return nil, fmt.Errorf("unexpected address %q", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := a.openWebSocket(ctx, ControlPath, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestLargeMultipartWebhookTunnel(t *testing.T) {
	const size = 201 << 20
	token := strings.Repeat("t", 64)
	hub := NewHub(validatedHubConfig(t, &HubConfig{MaxSessions: 4, RequestTimeout: 30 * time.Second, Nodes: []NodePolicy{{ID: "node", Services: []string{"webhook"}, HookPrefix: "/hooks", Token: token}}, Routes: []HookRoute{{Path: "/upload", Hook: "upload", Agents: []string{"node"}}}}))
	defer hub.Close()
	mux := http.NewServeMux()
	mux.HandleFunc(ControlPath, hub.ServeHTTP)
	mux.HandleFunc(DataPath, hub.ServeHTTP)
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		hub.ServeHook(w, r, RequestOrigin{ClientIP: "127.0.0.1"}, 256<<20)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "parse failed", 400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		file, _, err := r.FormFile("pkg")
		if err != nil {
			http.Error(w, "file missing", 400)
			return
		}
		defer file.Close()
		if _, ok := file.(*os.File); !ok {
			http.Error(w, "expected disk-backed upload", 500)
			return
		}
		hash := sha256.New()
		n, err := io.Copy(hash, file)
		if err != nil || n != size {
			http.Error(w, "wrong upload length", 400)
			return
		}
		fmt.Fprintf(w, "%x", hash.Sum(nil))
	})
	cfg := &AgentConfig{Server: "ws" + strings.TrimPrefix(server.URL, "http"), ID: "node", Token: token, MaxConnections: 2, WithWebhook: true, WebhookOnlyViaHub: true}
	cfg = validatedAgentConfig(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunAgent(ctx, cfg, AgentOptions{WebhookHandler: handler, Hooks: func() []HookInfo { return []HookInfo{{ID: "upload"}} }})
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		hub.mu.Lock()
		ready := hub.controls["node"] != nil
		hub.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent not connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	produced := make(chan error, 1)
	go func() {
		part, err := form.CreateFormFile("pkg", "app.war")
		if err == nil {
			_, err = io.CopyN(part, zeroReader{}, size)
		}
		if err == nil {
			err = form.Close()
		}
		writer.CloseWithError(err)
		produced <- err
	}()
	defer reader.Close()
	response, err := (&http.Client{Timeout: 35 * time.Second}).Post(server.URL+"/upload", form.FormDataContentType(), reader)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	expected := sha256.New()
	io.CopyN(expected, zeroReader{}, size)
	if response.StatusCode != 200 || string(body) != fmt.Sprintf("%x", expected.Sum(nil)) {
		t.Fatalf("upload failed: %d %s", response.StatusCode, body)
	}
	if err := <-produced; err != nil {
		t.Fatal(err)
	}
}

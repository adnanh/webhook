//go:build !hub && !agent

package app

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io/ioutil"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"text/template"
	"time"

	"github.com/ghodss/yaml"
	"github.com/xtulnx/webhook/internal/hook"
)

func TestConfigAdminCLI(t *testing.T) {
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	dir := t.TempDir()
	marker := filepath.Join(dir, "must-not-execute")
	hooks := filepath.Join(dir, "hooks.json")
	data, err := json.Marshal([]hook.Hook{{ID: "danger", ExecuteCommand: echo, PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: "write=" + marker}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, data, 0600); err != nil {
		t.Fatal(err)
	}
	// These settings would prevent normal startup or create runtime artifacts.
	// The config command must not apply any of them, including Admin credentials.
	config := filepath.Join(dir, "webhook.yaml")
	pid := filepath.Join(dir, "service.pid")
	runtimeDir := filepath.Join(dir, "runtime")
	raw := fmt.Sprintf("hooks: [%q]\nsecure: true\ncert: absent\nkey: absent\nadmin: false\nadmin-path: custom\nadmin-cookie-secure: true\npidfile: %q\nruntime-dir: %q\ncommand-user: nonexistent-config-admin-account\nnetwork: {mode: agent, agent: {server: 'wss://example.invalid', token_file: absent}}\n", hooks, pid, runtimeDir)
	if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "config", "admin", "--config", config)
	output := &buffer{}
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(cmd)
	addressPattern := regexp.MustCompile(`配置后台：(http://[^\s]+)`)
	tokenPattern := regexp.MustCompile(`临时访问令牌：([0-9a-f]{64})`)
	var address, token string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		text := output.String()
		addressMatch, tokenMatch := addressPattern.FindStringSubmatch(text), tokenPattern.FindStringSubmatch(text)
		if len(addressMatch) == 2 && len(tokenMatch) == 2 {
			address, token = addressMatch[1], tokenMatch[1]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if address == "" {
		t.Fatalf("configuration Admin did not start: %s", output)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Post(address+"api/auth/login", "application/json", strings.NewReader(`{"code":"`+token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 || response.Cookies()[0].Secure {
		t.Fatal("temporary authentication inherited edited service settings")
	}
	cookie := response.Cookies()[0]
	request, _ := http.NewRequest(http.MethodGet, address+"api/service-config", nil)
	request.AddCookie(cookie)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var document configurationDocument
	err = json.NewDecoder(response.Body).Decode(&document)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || document.Content != raw {
		t.Fatalf("configuration read failed: %d %v", response.StatusCode, err)
	}
	base := strings.TrimSuffix(address, "/admin/")
	for _, path := range []string{"/hooks/danger", "/status", "/__webhook_network/v1/control"} {
		response, err := client.Post(base+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("business route %s returned %d", path, response.StatusCode)
		}
	}
	for _, path := range []string{marker, pid, runtimeDir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("temporary Admin created a business artifact: %s (%v)", path, err)
		}
	}
	if runtime.GOOS != "windows" {
		// Browsers and transports can preconnect without sending an HTTP
		// request. These sockets must not consume the Admin shutdown budget.
		preconnect, err := net.DialTimeout("tcp", strings.TrimPrefix(base, "http://"), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer preconnect.Close()
		partial, err := net.DialTimeout("tcp", strings.TrimPrefix(base, "http://"), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer partial.Close()
		if _, err := partial.Write([]byte("GET /admin/ HTTP/1.1\r\nHost:")); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("temporary Admin did not shut down cleanly: %v\n%s", err, output.String())
			}
		case <-time.After(6 * time.Second):
			t.Fatal("temporary Admin did not exit on interrupt")
		}
	}
}

func TestWebhookCommandIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("command identity is Unix-only")
	}
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	binary, cleanup := buildWebhook(t)
	defer cleanup()
	echo, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			hs := []hook.Hook{
				{ID: "inherited", ExecuteCommand: echo, CaptureCommandOutput: true},
				{ID: "overridden", ExecuteCommand: echo, CaptureCommandOutput: true, CommandUser: account.Username, CommandGroup: strconv.Itoa(os.Getegid())},
				{ID: "invalid", ExecuteCommand: echo, CaptureCommandOutput: true, CommandUser: "webhook-user-that-does-not-exist"},
			}
			for i := range hs {
				hs[i].PassArgumentsToCommand = []hook.Argument{{Source: hook.SourceString, Name: "identity"}}
			}
			data, err := json.Marshal(hs)
			if err != nil {
				t.Fatal(err)
			}
			if format == "yaml" {
				data, err = yaml.JSONToYAML(data)
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "hooks."+format)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			settings := filepath.Join(t.TempDir(), "webhook.yaml")
			if err := os.WriteFile(settings, []byte(fmt.Sprintf("command-user: %s\ncommand-group: %d\n", account.Uid, os.Getegid())), 0600); err != nil {
				t.Fatal(err)
			}
			cmd, _, base := startWebhookServer(t, binary, path, "-config="+settings)
			defer killAndWait(cmd)
			want := fmt.Sprintf("identity: uid=%d gid=%d user=%s home=%s", os.Geteuid(), os.Getegid(), account.Username, account.HomeDir)
			for _, id := range []string{"inherited", "overridden"} {
				status, out := doJSONHookRequest(t, base, id)
				if status != 200 || !strings.Contains(out, want) {
					t.Fatalf("%s: status=%d output=%s", id, status, out)
				}
			}
			if status, _ := doJSONHookRequest(t, base, "invalid"); status != 500 {
				t.Fatalf("unknown account status=%d", status)
			}
		})
	}
}

func TestStaticParams(t *testing.T) {
	// FIXME(moorereason): incorporate this test into TestWebhook.
	//   Need to be able to execute a binary with a space in the filename.
	if runtime.GOOS == "windows" {
		t.Skip("Skipping on Windows")
	}

	spHeaders := make(map[string]interface{})
	spHeaders["User-Agent"] = "curl/7.54.0"
	spHeaders["Accept"] = "*/*"

	// case 2: binary with spaces in its name
	d1 := []byte("#!/bin/sh\n/bin/echo\n")
	err := ioutil.WriteFile("/tmp/with space", d1, 0755)
	if err != nil {
		t.Fatalf("%v", err)
	}
	defer os.Remove("/tmp/with space")

	spHook := &hook.Hook{
		ID:                      "static-params-name-space",
		ExecuteCommand:          "/tmp/with space",
		CommandWorkingDirectory: "/tmp",
		ResponseMessage:         "success",
		CaptureCommandOutput:    true,
		PassArgumentsToCommand: []hook.Argument{
			hook.Argument{Source: "string", Name: "passed"},
		},
	}

	b := &bytes.Buffer{}
	log.SetOutput(b)

	r := &hook.Request{
		ID:      "test",
		Headers: spHeaders,
	}
	_, err = handleHook(spHook, r)
	if err != nil {
		t.Fatalf("Unexpected error: %v\n", err)
	}
	matched, _ := regexp.MatchString("(?s)command output: .*static-params-name-space", b.String())
	if !matched {
		t.Fatalf("Unexpected log output:\n%sn", b)
	}
}

func TestNetworkAgentForwardStartsWithoutHub(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	webhook, cleanup := buildWebhook(t)
	defer cleanup()
	attempted := make(chan struct{}, 1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case attempted <- struct{}{}:
		default:
		}
		http.Error(w, "hub unavailable", http.StatusServiceUnavailable)
	}))
	defer hub.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "node.token"), []byte(strings.Repeat("x", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	host, port := serverAddress(t)
	configPath := filepath.Join(dir, "agent.yaml")
	config := fmt.Sprintf(`mode: agent
agent:
  server: %s
  id: host-proxy
  token_file: node.token
  services:
    - name: ssh
      target: host.docker.internal:22
  allow_public_listen: true
  forwards:
    - listen: "0.0.0.0:%s"
      to: dev-jasonliao/web
  max_connections: 8
`, "ws"+strings.TrimPrefix(hub.URL, "http"), port)
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(webhook, "-network-config", configPath)
	cmd.Env = webhookEnv()
	output := &buffer{}
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(cmd)
	select {
	case <-attempted:
	case <-time.After(5 * time.Second):
		t.Fatalf("agent did not attempt to connect to Hub: %s", output.String())
	}
	for i := 0; i < 2; i++ {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), time.Second)
		if err != nil {
			t.Fatalf("forward is not listening without Hub: %v\n%s", err, output.String())
		}
		_ = conn.Close()
	}
}

func TestNetworkHubStartsWithoutHooks(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	webhook, cleanup := buildWebhook(t)
	defer cleanup()
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "node.token")
	if err := os.WriteFile(tokenPath, []byte(strings.Repeat("x", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "network.yaml")
	config := "mode: hub\nhub:\n  nodes:\n    - id: node\n      token_file: node.token\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	host, port := serverAddress(t)
	cmd := exec.Command(webhook, "-network-config", configPath, "-ip", host, "-port", port)
	cmd.Env = webhookEnv()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(cmd)
	authority := net.JoinHostPort(host, port)
	base := "http://" + authority
	waitForServerReady(t, authority, http.DefaultClient)
	statusRes, err := http.Get(base + "/status")
	if err != nil {
		t.Fatal(err)
	}
	var health struct {
		Status string `json:"status"`
	}
	err = json.NewDecoder(statusRes.Body).Decode(&health)
	statusRes.Body.Close()
	if err != nil || health.Status != "ok" {
		t.Fatalf("pure Hub health = %q, err=%v", health.Status, err)
	}
	res, err := http.Get(base + "/__webhook_network/v1/control")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("network control returned %d, want 401", res.StatusCode)
	}
}

func TestWebhookExecutionPreparationAndOutputLimit(t *testing.T) {
	hookecho, cleanupEcho := buildHookecho(t)
	defer cleanupEcho()
	webhook, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()
	hooks := hook.Hooks{
		{ID: "output", ExecuteCommand: hookecho, CaptureCommandOutput: true,
			PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceString, Name: strings.Repeat("x", 4096)}}},
		{ID: "missing", ExecuteCommand: hookecho, CaptureCommandOutput: true,
			PassArgumentsToCommand: []hook.Argument{{Source: hook.SourceQuery, Name: "required"}}},
	}
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			data, err := json.Marshal(hooks)
			if err != nil {
				t.Fatal(err)
			}
			if format == "yaml" {
				data, err = yaml.JSONToYAML(data)
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "hooks."+format)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			cmd, _, base := startWebhookServer(t, webhook, path, "-command-output-limit=128")
			defer killAndWait(cmd)
			status, body := doJSONHookRequest(t, base, "output")
			const notice = "\n[webhook: command output truncated]\n"
			if status != http.StatusOK || len(body) != 128+len(notice) || !strings.HasSuffix(body, notice) {
				t.Fatalf("limited output: status=%d bytes=%d body=%q", status, len(body), body)
			}
			status, _ = doJSONHookRequest(t, base, "missing")
			if status != http.StatusInternalServerError {
				t.Fatalf("missing input status=%d", status)
			}
			// A preparation failure must not prevent the next valid request.
			status, _ = doJSONHookRequest(t, base, "missing?required=provided")
			if status != http.StatusOK {
				t.Fatalf("valid input status=%d", status)
			}
		})
	}
}

func TestNetworkHubMainConfig(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	webhook, cleanup := buildWebhook(t)
	defer cleanup()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "node.token"), []byte(strings.Repeat("x", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	standalone := "mode: hub\nhub:\n  nodes:\n    - id: node\n      token_file: node.token\n"
	if err := os.WriteFile(filepath.Join(dir, "network.yaml"), []byte(standalone), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		config string
		args   []string
	}{
		{"inline", "network:\n  " + strings.ReplaceAll(strings.TrimSuffix(standalone, "\n"), "\n", "\n  ") + "\n", nil},
		{"referenced", "network-config: network.yaml\n", nil},
		{"cli override", "network:\n  mode: invalid\n", []string{"-network-config", filepath.Join(dir, "network.yaml")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(test.name, " ", "-")+".yaml")
			if err := os.WriteFile(path, []byte(test.config), 0600); err != nil {
				t.Fatal(err)
			}
			host, port := serverAddress(t)
			args := append([]string{"-c", path, "-ip", host, "-port", port}, test.args...)
			cmd := exec.Command(webhook, args...)
			cmd.Env = webhookEnv()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer killAndWait(cmd)
			authority := net.JoinHostPort(host, port)
			waitForServerReady(t, authority, http.DefaultClient)
			res, err := http.Get("http://" + authority + "/__webhook_network/v1/control")
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("network control returned %d, want 401", res.StatusCode)
			}
		})
	}
	conflict := filepath.Join(dir, "conflict.yaml")
	if err := os.WriteFile(conflict, []byte("network: {}\nnetwork-config: network.yaml\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(webhook, "-c", conflict).CombinedOutput()
	if err == nil || !strings.Contains(string(output), "cannot set both network and network-config") {
		t.Fatalf("expected a config conflict, got %v: %s", err, output)
	}
}

func TestNetworkAgentWithHTTPSWebhook(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	webhook, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()
	dir := t.TempDir()
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsServer.Close()
	certificate := tlsServer.TLS.Certificates[0]
	privateKey, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "agent.token"), []byte(strings.Repeat("x", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	hubHost, hubPort := serverAddress(t)
	agentHost, agentPort := serverAddress(t)
	for agentPort == hubPort {
		agentHost, agentPort = serverAddress(t)
	}
	hubConfig := `mode: hub
hub:
  nodes:
    - id: agent
      token_file: agent.token
      services: [webhook]
  hook_routes:
    - path: /public/deploy
      hook: deploy
      agents: [agent]
`
	hubConfigPath := filepath.Join(dir, "hub.yaml")
	if err := os.WriteFile(hubConfigPath, []byte(hubConfig), 0600); err != nil {
		t.Fatal(err)
	}
	agentConfig := fmt.Sprintf(`mode: agent
agent:
  server: ws://%s
  id: agent
  token_file: agent.token
  with_webhook: true
`, net.JoinHostPort(hubHost, hubPort))
	agentConfigPath := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(agentConfigPath, []byte(agentConfig), 0600); err != nil {
		t.Fatal(err)
	}
	hooksPath := filepath.Join(dir, "hooks.json")
	hooks := fmt.Sprintf(`[{"id":"deploy","execute-command":%q,"response-message":"started","http-methods":["POST"],"trigger-rule":{"match":{"type":"ip-whitelist","ip-range":"127.0.0.1"}}}]`, hookecho)
	if err := os.WriteFile(hooksPath, []byte(hooks), 0600); err != nil {
		t.Fatal(err)
	}
	hubCmd := exec.Command(webhook, "-network-config", hubConfigPath, "-ip", hubHost, "-port", hubPort)
	hubCmd.Env = webhookEnv()
	if err := hubCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(hubCmd)
	waitForServerReady(t, net.JoinHostPort(hubHost, hubPort), http.DefaultClient)
	agentCmd := exec.Command(webhook, "-network-config", agentConfigPath, "-hooks", hooksPath, "-ip", agentHost, "-port", agentPort, "-secure", "-cert", certPath, "-key", keyPath)
	agentCmd.Env = webhookEnv()
	if err := agentCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(agentCmd)
	waitForServer(t, tlsServer.Client(), "https://"+net.JoinHostPort(agentHost, agentPort)+"/", http.StatusOK, 5*time.Second)
	url := "http://" + net.JoinHostPort(hubHost, hubPort) + "/public/deploy"
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err := http.Post(url, "text/plain", nil)
		if err == nil {
			body, _ := ioutil.ReadAll(res.Body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && string(body) == "started" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("hub did not route registered hook: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestNetworkAgentWebhookOnlyViaHub(t *testing.T) {
	if !supportsNetwork {
		t.Skip("requires network build")
	}
	webhook, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent.token"), []byte(strings.Repeat("x", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	hubHost, hubPort := serverAddress(t)
	agentHost, agentPort := serverAddress(t)
	for agentPort == hubPort {
		agentHost, agentPort = serverAddress(t)
	}
	hubConfig := `mode: hub
hub:
  transport_prefix: /agent/v1/
  agent_groups:
    release: ["re:ag(ent)"]
  nodes:
    - id: agent
      token_file: agent.token
      services: [webhook]
  hook_routes:
    - path: /public/deploy
      hook: dev/deploy/web
      groups: [release]
    - prefix: /hooks_sub/
      agents: ["ag*"]
      hooks: [dev/deploy/web]
    - prefix: /hooks_sub/dev/
      groups: [release]
      hooks: [deploy/web]
      deny_ips: [127.0.0.1]
    - prefix: /release/
      groups: [release]
`
	hubConfigPath := filepath.Join(dir, "hub.yaml")
	if err := os.WriteFile(hubConfigPath, []byte(hubConfig), 0600); err != nil {
		t.Fatal(err)
	}
	hooksPath := filepath.Join(dir, "hooks.json")
	agentConfig := fmt.Sprintf(`hooks: [%q]
network:
  mode: agent
  agent:
    server: ws://%s
    transport_prefix: /agent/v1
    id: agent
    token_file: agent.token
    with_webhook: true
    webhook_only_via_hub: true
`, hooksPath, net.JoinHostPort(hubHost, hubPort))
	agentConfigPath := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(agentConfigPath, []byte(agentConfig), 0600); err != nil {
		t.Fatal(err)
	}
	hooks := fmt.Sprintf(`[{"id":"dev/deploy/web","execute-command":%q,"response-message":"started","http-methods":["POST"],"trigger-rule":{"and":[{"match":{"type":"ip-whitelist","ip-range":"127.0.0.1"}},{"match":{"type":"value","value":"127.0.0.1","parameter":{"source":"request","name":"remote-addr"}}}]}}]`, hookecho)
	if err := os.WriteFile(hooksPath, []byte(hooks), 0600); err != nil {
		t.Fatal(err)
	}
	hubCmd := exec.Command(webhook, "-network-config", hubConfigPath, "-ip", hubHost, "-port", hubPort)
	hubCmd.Env = webhookEnv()
	if err := hubCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(hubCmd)
	waitForServerReady(t, net.JoinHostPort(hubHost, hubPort), http.DefaultClient)
	agentCmd := exec.Command(webhook, "-c", agentConfigPath, "-ip", agentHost, "-port", agentPort)
	agentCmd.Env = webhookEnv()
	if err := agentCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killAndWait(agentCmd)
	url := "http://" + net.JoinHostPort(hubHost, hubPort) + "/public/deploy"
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err := http.Post(url, "text/plain", nil)
		if err == nil {
			body, _ := ioutil.ReadAll(res.Body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && string(body) == "started" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("hub did not route in-process hook: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	base := "http://" + net.JoinHostPort(hubHost, hubPort)
	for _, test := range []struct {
		path string
		code int
	}{
		{"/release/dev/deploy/web", http.StatusOK},
		{"/release/unknown/web", http.StatusNotFound},
		{"/hooks_sub/dev/deploy/web", http.StatusForbidden},
		{"/hooks_sub/outside/allowlist", http.StatusNotFound},
	} {
		res, err := http.Post(base+test.path, "text/plain", nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != test.code {
			t.Errorf("%s: status %d, want %d", test.path, res.StatusCode, test.code)
		}
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(agentHost, agentPort), 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("agent unexpectedly opened the local webhook port")
	}
}

func TestWebhook(t *testing.T) {
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()

	webhook, cleanupWebhookFn := buildWebhook(t)
	defer cleanupWebhookFn()

	for _, hookTmpl := range []string{"testdata/hooks.json.tmpl", "testdata/hooks.yaml.tmpl"} {
		configPath, cleanupConfigFn := genConfig(t, hookecho, hookTmpl)
		defer cleanupConfigFn()

		runTest := func(t *testing.T, tt hookHandlerTest, authority string, bindArgs []string, httpClient *http.Client) {
			args := []string{fmt.Sprintf("-hooks=%s", configPath), "-debug"}
			args = append(args, bindArgs...)

			if len(tt.cliMethods) != 0 {
				args = append(args, "-http-methods="+strings.Join(tt.cliMethods, ","))
			}

			// Setup a buffer for capturing webhook logs for later evaluation
			b := &buffer{}

			cmd := exec.Command(webhook, args...)
			cmd.Stderr = b
			cmd.Env = webhookEnv()
			cmd.Args[0] = "webhook"
			if err := cmd.Start(); err != nil {
				t.Fatalf("failed to start webhook: %s", err)
			}
			defer killAndWait(cmd)

			waitForServerReady(t, authority, httpClient)

			url := fmt.Sprintf("http://%s/hooks/%s", authority, tt.id)

			req, err := http.NewRequest(tt.method, url, ioutil.NopCloser(strings.NewReader(tt.body)))
			if err != nil {
				t.Errorf("New request failed: %s", err)
			}

			for k, v := range tt.headers {
				req.Header.Add(k, v)
			}

			var res *http.Response

			req.Header.Add("Content-Type", tt.contentType)
			req.ContentLength = int64(len(tt.body))

			res, err = httpClient.Do(req)
			if err != nil {
				t.Errorf("client.Do failed: %s", err)
			}

			body, err := ioutil.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Errorf("POST %q: failed to ready body: %s", tt.desc, err)
			}

			// Test body
			{
				var bodyFailed bool

				if tt.bodyIsRE {
					bodyFailed = string(body) == tt.respBody
				} else {
					r := regexp.MustCompile(tt.respBody)
					bodyFailed = !r.Match(body)
				}

				if res.StatusCode != tt.respStatus || bodyFailed {
					t.Errorf("failed %q (id: %s):\nexpected status: %#v, response: %s\ngot status: %#v, response: %s\ncommand output:\n%s\n", tt.desc, tt.id, tt.respStatus, tt.respBody, res.StatusCode, body, b)
				}
			}

			if tt.logMatch == "" {
				return
			}

			// There's the potential for a race condition below where we
			// try to read the logs buffer b before the logs have been
			// flushed by the webhook process. Kill the process to flush
			// the logs.
			killAndWait(cmd)

			matched, _ := regexp.MatchString(tt.logMatch, b.String())
			if !matched {
				t.Errorf("failed log match for %q (id: %s):\nmatch pattern: %q\ngot:\n%s", tt.desc, tt.id, tt.logMatch, b)
			}
		}
		for _, tt := range hookHandlerTests {
			ip, port := serverAddress(t)

			t.Run(tt.desc+"@"+hookTmpl, func(t *testing.T) {
				runTest(t, tt, fmt.Sprintf("%s:%s", ip, port),
					[]string{
						fmt.Sprintf("-ip=%s", ip),
						fmt.Sprintf("-port=%s", port),
					},
					&http.Client{},
				)
			})
		}

		// run a single test using socket rather than TCP binding - wrap in an
		// anonymous function so the deferred cleanup happens at the right time
		func() {
			socketPath, transport, cleanup, err := prepareTestSocket(hookTmpl)
			if err != nil {
				t.Fatal(err)
			}
			if cleanup != nil {
				defer cleanup()
			}

			tt := hookHandlerTests[0]
			t.Run(tt.desc+":socket@"+hookTmpl, func(t *testing.T) {
				runTest(t, tt, "socket",
					[]string{
						fmt.Sprintf("-socket=%s", socketPath),
					},
					&http.Client{
						Transport: transport,
					})
			})
		}()
	}
}

func buildHookecho(t *testing.T) (binPath string, cleanupFn func()) {
	tmp, err := ioutil.TempDir("", "hookecho-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cleanupFn == nil {
			os.RemoveAll(tmp)
		}
	}()

	binPath = filepath.Join(tmp, "hookecho")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	gobin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(gobin, "build", "-o", binPath, "testdata/hookecho.go")
	if err := cmd.Run(); err != nil {
		t.Fatalf("Building hookecho: %v", err)
	}

	return binPath, func() { os.RemoveAll(tmp) }
}

func genConfig(t *testing.T, bin, hookTemplate string) (configPath string, cleanupFn func()) {
	tmpl := template.Must(template.ParseFiles(hookTemplate))

	tmp, err := ioutil.TempDir("", "webhook-config-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cleanupFn == nil {
			os.RemoveAll(tmp)
		}
	}()

	outputBaseName := filepath.Ext(filepath.Ext(hookTemplate))

	path := filepath.Join(tmp, outputBaseName)
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Creating config template: %v", err)
	}
	defer file.Close()

	data := struct{ Hookecho string }{filepath.FromSlash(bin)}
	if runtime.GOOS == "windows" {
		// Simulate escaped backslashes on Windows.
		data.Hookecho = strings.Replace(data.Hookecho, `\`, `\\`, -1)
	}
	if err := tmpl.Execute(file, data); err != nil {
		t.Fatalf("Executing template: %v", err)
	}

	return path, func() { os.RemoveAll(tmp) }
}

func buildWebhook(t *testing.T) (binPath string, cleanupFn func()) {
	tmp, err := ioutil.TempDir("", "webhook-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cleanupFn == nil {
			os.RemoveAll(tmp)
		}
	}()

	binPath = filepath.Join(tmp, "webhook")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	gobin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(gobin, append([]string{"build"}, testBuildArgs("-o", binPath, "../../cmd/webhook")...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Building webhook: %v\n%s", err, output)
	}

	return binPath, func() { os.RemoveAll(tmp) }
}

func serverAddress(t *testing.T) (string, string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		ln, err = net.Listen("tcp6", "[::1]:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("Failed to split network address: %v", err)
	}
	return host, port
}

func waitForServerReady(t *testing.T, authority string, httpClient *http.Client) {
	waitForServer(t,
		httpClient,
		fmt.Sprintf("http://%s/", authority),
		http.StatusOK,
		5*time.Second)
}

const pollInterval = 200 * time.Millisecond

func waitForServer(t *testing.T, httpClient *http.Client, url string, status int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(pollInterval)
		res, err := httpClient.Get(url)
		if err != nil {
			continue
		}
		if res.StatusCode == status {
			return
		}
	}
	t.Fatalf("Server failed to respond in %v", timeout)
}

func startWebhookServer(t *testing.T, webhookBin, configPath string, extraArgs ...string) (*exec.Cmd, *buffer, string) {
	t.Helper()

	ip, port := serverAddress(t)
	args := []string{
		fmt.Sprintf("-hooks=%s", configPath),
		fmt.Sprintf("-ip=%s", ip),
		fmt.Sprintf("-port=%s", port),
		"-debug",
	}
	args = append(args, extraArgs...)

	logs := &buffer{}

	cmd := exec.Command(webhookBin, args...)
	cmd.Stderr = logs
	cmd.Env = webhookEnv()
	cmd.Args[0] = "webhook"
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start webhook: %s", err)
	}

	waitForServerReady(t, net.JoinHostPort(ip, port), &http.Client{})

	return cmd, logs, "http://" + net.JoinHostPort(ip, port)
}

func doJSONHookRequestResult(baseURL, hookID string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, baseURL+"/hooks/"+hookID, bytes.NewBufferString(`{}`))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = int64(len(`{}`))

	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()

	body, err := ioutil.ReadAll(res.Body)
	if err != nil {
		return 0, "", err
	}

	return res.StatusCode, string(body), nil
}

func doJSONHookRequest(t *testing.T, baseURL, hookID string) (int, string) {
	t.Helper()

	status, body, err := doJSONHookRequestResult(baseURL, hookID)
	if err != nil {
		t.Fatalf("failed to execute request: %v", err)
	}

	return status, body
}

func doMultipartHookRequest(t *testing.T, baseURL, hookID, fieldName, fileName string, data []byte) (int, string) {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatalf("failed to create multipart form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("failed to write multipart payload: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("failed to close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, baseURL+"/hooks/"+hookID, bytes.NewReader(body.Bytes()))
	if err != nil {
		t.Fatalf("failed to create multipart request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.ContentLength = int64(body.Len())

	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("failed to execute multipart request: %v", err)
	}
	defer res.Body.Close()

	respBody, err := ioutil.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("failed to read multipart response body: %v", err)
	}

	return res.StatusCode, string(respBody)
}

func waitForBufferContains(t *testing.T, b *buffer, needle string, timeout time.Duration) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), needle) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("buffer did not contain %q within %v; got:\n%s", needle, timeout, b.String())
}

// webhookEnv returns the process environment without any existing hook
// namespace variables.
func webhookEnv() (env []string) {
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, hook.EnvNamespace) {
			continue
		}
		env = append(env, v)
	}
	return
}

func TestWebhookKeepFileEnvironment(t *testing.T) {
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()

	webhookBin, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()

	uploadDir := filepath.Join(t.TempDir(), "uploads with spaces")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, uploadDir)
	}

	tests := []struct {
		name        string
		id          string
		fieldName   string
		fileName    string
		fileContent string
		fileEnv     string
		nameEnv     string
	}{
		{
			name:        "default field name",
			id:          "keep-file-environment",
			fieldName:   "pkg",
			fileName:    "pkg.tar.gz",
			fileContent: "payload-data",
			fileEnv:     "HOOK_FILE_PKG",
			nameEnv:     "HOOK_FILENAME_PKG",
		},
		{
			name:        "special field name",
			id:          "keep-file-environment-special-name",
			fieldName:   "pkg-name",
			fileName:    "pkg-name.txt",
			fileContent: "special-data",
			fileEnv:     "HOOK_FILE_PKG-NAME",
			nameEnv:     "HOOK_FILENAME_PKG-NAME",
		},
	}

	for _, hookTmpl := range []string{"testdata/hooks.json.tmpl", "testdata/hooks.yaml.tmpl"} {
		configPath, cleanupConfig := genConfig(t, hookecho, hookTmpl)
		defer cleanupConfig()

		for _, tt := range tests {
			t.Run(tt.name+"@"+hookTmpl, func(t *testing.T) {
				cmd, _, baseURL := startWebhookServer(t, webhookBin, configPath)
				defer killAndWait(cmd)

				status, body := doMultipartHookRequest(t, baseURL, tt.id, tt.fieldName, tt.fileName, []byte(tt.fileContent))
				if status != http.StatusOK {
					t.Fatalf("expected status 200, got %d: %s", status, body)
				}

				if !strings.Contains(body, "arg: cat-env-file="+tt.fileEnv) {
					t.Fatalf("response did not contain file env arg: %s", body)
				}
				if !strings.Contains(body, tt.nameEnv+"="+tt.fileName) {
					t.Fatalf("response did not contain filename env %s=%s: %s", tt.nameEnv, tt.fileName, body)
				}
				if !strings.Contains(body, "file: "+tt.fileEnv+"="+tt.fileContent) {
					t.Fatalf("response did not contain file contents for %s: %s", tt.fileEnv, body)
				}

				// Read the explicitly quoted path instead of splitting the joined
				// environment line on spaces or accidentally consuming a newline.
				match := regexp.MustCompile(`(?m)^file-path: ` + regexp.QuoteMeta(tt.fileEnv) + `=("[^\r\n]*")\r?$`).FindStringSubmatch(body)
				if len(match) != 2 {
					t.Fatalf("could not extract temp file path from response: %s", body)
				}

				path, err := strconv.Unquote(match[1])
				if err != nil {
					t.Fatalf("decode temp file path %q: %v", match[1], err)
				}
				if !strings.Contains(path, "uploads with spaces") {
					t.Fatalf("temp file path lost its directory: %q", path)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("expected temp file %q to be removed after execution, stat err=%v", path, err)
				}
			})
		}
	}
}

func TestWebhookCommandTimeout(t *testing.T) {
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()

	webhookBin, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()

	tests := []struct {
		name            string
		id              string
		extraArgs       []string
		wantStatus      int
		wantContains    []string
		wantNotContains []string
		minElapsed      time.Duration
		maxElapsed      time.Duration
	}{
		{
			name:            "global default timeout",
			id:              "command-timeout-default",
			extraArgs:       []string{"-command-timeout=100ms"},
			wantStatus:      http.StatusInternalServerError,
			wantContains:    nil,
			wantNotContains: []string{"slept:"},
			maxElapsed:      220 * time.Millisecond,
		},
		{
			name:            "hook timeout",
			id:              "command-timeout-hook",
			wantStatus:      http.StatusInternalServerError,
			wantContains:    nil,
			wantNotContains: []string{"slept:"},
			maxElapsed:      220 * time.Millisecond,
		},
		{
			name:            "hook timeout override disabled",
			id:              "command-timeout-unlimited",
			extraArgs:       []string{"-command-timeout=100ms"},
			wantStatus:      http.StatusOK,
			wantContains:    []string{"arg: sleep=250ms", "slept: 250ms"},
			wantNotContains: nil,
			minElapsed:      220 * time.Millisecond,
		},
	}

	for _, hookTmpl := range []string{"testdata/hooks.json.tmpl", "testdata/hooks.yaml.tmpl"} {
		configPath, cleanupConfig := genConfig(t, hookecho, hookTmpl)
		defer cleanupConfig()

		for _, tt := range tests {
			t.Run(tt.name+"@"+hookTmpl, func(t *testing.T) {
				cmd, _, baseURL := startWebhookServer(t, webhookBin, configPath, tt.extraArgs...)
				defer killAndWait(cmd)

				start := time.Now()
				status, body := doJSONHookRequest(t, baseURL, tt.id)
				elapsed := time.Since(start)

				if status != tt.wantStatus {
					t.Fatalf("expected status %d, got %d: %s", tt.wantStatus, status, body)
				}
				for _, want := range tt.wantContains {
					if !strings.Contains(body, want) {
						t.Fatalf("response missing %q: %s", want, body)
					}
				}
				for _, notWant := range tt.wantNotContains {
					if strings.Contains(body, notWant) {
						t.Fatalf("response unexpectedly contained %q: %s", notWant, body)
					}
				}
				if tt.minElapsed > 0 && elapsed < tt.minElapsed {
					t.Fatalf("request completed too quickly: got %v, want >= %v", elapsed, tt.minElapsed)
				}
				if tt.maxElapsed > 0 && elapsed > tt.maxElapsed {
					t.Fatalf("request completed too slowly: got %v, want <= %v", elapsed, tt.maxElapsed)
				}
			})
		}
	}
}

func TestWebhookMaxConcurrency(t *testing.T) {
	hookecho, cleanupHookecho := buildHookecho(t)
	defer cleanupHookecho()

	webhookBin, cleanupWebhook := buildWebhook(t)
	defer cleanupWebhook()

	limitedTests := []struct {
		name        string
		id          string
		extraArgs   []string
		limitNeedle string
	}{
		{
			name:        "global default limit",
			id:          "max-concurrency-default",
			extraArgs:   []string{"-max-concurrency=1"},
			limitNeedle: "Hook concurrency limit exceeded. Please try again later.",
		},
		{
			name:        "service total limit",
			id:          "max-concurrency-unlimited",
			extraArgs:   []string{"-max-total-concurrency=1"},
			limitNeedle: "Service concurrency limit exceeded. Please try again later.",
		},
		{
			name:        "hook limit",
			id:          "max-concurrency-hook",
			extraArgs:   nil,
			limitNeedle: "Hook concurrency limit exceeded. Please try again later.",
		},
	}

	for _, hookTmpl := range []string{"testdata/hooks.json.tmpl", "testdata/hooks.yaml.tmpl"} {
		configPath, cleanupConfig := genConfig(t, hookecho, hookTmpl)
		defer cleanupConfig()

		for _, tt := range limitedTests {
			t.Run(tt.name+"@"+hookTmpl, func(t *testing.T) {
				cmd, logs, baseURL := startWebhookServer(t, webhookBin, configPath, tt.extraArgs...)
				defer killAndWait(cmd)

				type result struct {
					status int
					body   string
					err    error
				}

				firstDone := make(chan result, 1)
				go func() {
					status, body, err := doJSONHookRequestResult(baseURL, tt.id)
					firstDone <- result{status: status, body: body, err: err}
				}()

				waitForBufferContains(t, logs, "executing", time.Second)

				secondStatus, secondBody := doJSONHookRequest(t, baseURL, tt.id)
				firstResult := <-firstDone
				if firstResult.err != nil {
					t.Fatalf("first request failed: %v", firstResult.err)
				}

				if secondStatus != http.StatusServiceUnavailable {
					t.Fatalf("expected second request to return 503, got %d: %s", secondStatus, secondBody)
				}
				if !strings.Contains(secondBody, tt.limitNeedle) {
					t.Fatalf("expected second response to contain %q: %s", tt.limitNeedle, secondBody)
				}
				if firstResult.status != http.StatusOK {
					t.Fatalf("expected first request to succeed, got %d: %s", firstResult.status, firstResult.body)
				}
				if !strings.Contains(firstResult.body, "slept: 250ms") {
					t.Fatalf("expected first response to contain sleep output: %s", firstResult.body)
				}
			})
		}

		t.Run("hook limit override disabled@"+hookTmpl, func(t *testing.T) {
			cmd, _, baseURL := startWebhookServer(t, webhookBin, configPath, "-max-concurrency=1")
			defer killAndWait(cmd)

			type result struct {
				status int
				body   string
				err    error
			}

			results := make(chan result, 2)
			start := time.Now()
			for i := 0; i < 2; i++ {
				go func() {
					status, body, err := doJSONHookRequestResult(baseURL, "max-concurrency-unlimited")
					results <- result{status: status, body: body, err: err}
				}()
			}

			first := <-results
			second := <-results
			elapsed := time.Since(start)

			for _, result := range []result{first, second} {
				if result.err != nil {
					t.Fatalf("request failed: %v", result.err)
				}
				if result.status != http.StatusOK {
					t.Fatalf("expected request to succeed, got %d: %s", result.status, result.body)
				}
				if !strings.Contains(result.body, "slept: 250ms") {
					t.Fatalf("expected response to contain sleep output: %s", result.body)
				}
			}
			if elapsed > 450*time.Millisecond {
				t.Fatalf("expected unlimited override to allow parallel execution, took %v", elapsed)
			}
		})
	}
}

type hookHandlerTest struct {
	desc        string
	id          string
	cliMethods  []string
	method      string
	headers     map[string]string
	contentType string
	body        string
	bodyIsRE    bool

	respStatus int
	respBody   string
	logMatch   string
}

var hookHandlerTests = []hookHandlerTest{
	{
		"github",
		"github",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "f68df0375d7b03e3eb29b4cf9f9ec12e08f42ff8"},
		"application/json",
		`{
			"after":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
			"before":"17c497ccc7cca9c2f735aa07e9e3813060ce9a6a",
			"commits":[
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"c441029cf673f84c8b7db52d0a5944ee5c52ff89",
					"message":"Test",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T13:50:07-08:00",
					"url":"https://github.com/octokitty/testing/commit/c441029cf673f84c8b7db52d0a5944ee5c52ff89"
				},
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"36c5f2243ed24de58284a96f2a643bed8c028658",
					"message":"This is me testing the windows client.",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T14:07:13-08:00",
					"url":"https://github.com/octokitty/testing/commit/36c5f2243ed24de58284a96f2a643bed8c028658"
				},
				{
					"added":[
						"words/madame-bovary.txt"
					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
					"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
					"modified":[

					],
					"removed":[
						"madame-bovary.txt"
					],
					"timestamp":"2013-03-12T08:14:29-07:00",
					"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
				}
			],
			"compare":"https://github.com/octokitty/testing/compare/17c497ccc7cc...1481a2de7b2a",
			"created":false,
			"deleted":false,
			"forced":false,
			"head_commit":{
				"added":[
					"words/madame-bovary.txt"
				],
				"author":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"committer":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"distinct":true,
				"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
				"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
				"modified":[

				],
				"removed":[
					"madame-bovary.txt"
				],
				"timestamp":"2013-03-12T08:14:29-07:00",
				"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
			},
			"pusher":{
				"email":"lolwut@noway.biz",
				"name":"Garen Torikian"
			},
			"ref":"refs/heads/master",
			"repository":{
				"created_at":1332977768,
				"description":"",
				"fork":false,
				"forks":0,
				"has_downloads":true,
				"has_issues":true,
				"has_wiki":true,
				"homepage":"",
				"id":3860742,
				"language":"Ruby",
				"master_branch":"master",
				"name":"testing",
				"open_issues":2,
				"owner":{
					"email":"lolwut@noway.biz",
					"name":"octokitty"
				},
				"private":false,
				"pushed_at":1363295520,
				"size":2156,
				"stargazers":1,
				"url":"https://github.com/octokitty/testing",
				"watchers":1
			}
		}`,
		false,
		http.StatusOK,
		`arg: 1481a2de7b2a7d02428ad93446ab166be7793fbb lolwut@noway.biz
env: HOOK_head_commit.timestamp=2013-03-12T08:14:29-07:00
`,
		``,
	},
	{
		"github-multi-sig",
		"github-multi-sig",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "f68df0375d7b03e3eb29b4cf9f9ec12e08f42ff8"},
		"application/json",
		`{
			"after":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
			"before":"17c497ccc7cca9c2f735aa07e9e3813060ce9a6a",
			"commits":[
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"c441029cf673f84c8b7db52d0a5944ee5c52ff89",
					"message":"Test",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T13:50:07-08:00",
					"url":"https://github.com/octokitty/testing/commit/c441029cf673f84c8b7db52d0a5944ee5c52ff89"
				},
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"36c5f2243ed24de58284a96f2a643bed8c028658",
					"message":"This is me testing the windows client.",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T14:07:13-08:00",
					"url":"https://github.com/octokitty/testing/commit/36c5f2243ed24de58284a96f2a643bed8c028658"
				},
				{
					"added":[
						"words/madame-bovary.txt"
					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
					"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
					"modified":[

					],
					"removed":[
						"madame-bovary.txt"
					],
					"timestamp":"2013-03-12T08:14:29-07:00",
					"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
				}
			],
			"compare":"https://github.com/octokitty/testing/compare/17c497ccc7cc...1481a2de7b2a",
			"created":false,
			"deleted":false,
			"forced":false,
			"head_commit":{
				"added":[
					"words/madame-bovary.txt"
				],
				"author":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"committer":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"distinct":true,
				"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
				"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
				"modified":[

				],
				"removed":[
					"madame-bovary.txt"
				],
				"timestamp":"2013-03-12T08:14:29-07:00",
				"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
			},
			"pusher":{
				"email":"lolwut@noway.biz",
				"name":"Garen Torikian"
			},
			"ref":"refs/heads/master",
			"repository":{
				"created_at":1332977768,
				"description":"",
				"fork":false,
				"forks":0,
				"has_downloads":true,
				"has_issues":true,
				"has_wiki":true,
				"homepage":"",
				"id":3860742,
				"language":"Ruby",
				"master_branch":"master",
				"name":"testing",
				"open_issues":2,
				"owner":{
					"email":"lolwut@noway.biz",
					"name":"octokitty"
				},
				"private":false,
				"pushed_at":1363295520,
				"size":2156,
				"stargazers":1,
				"url":"https://github.com/octokitty/testing",
				"watchers":1
			}
		}`,
		false,
		http.StatusOK,
		`arg: 1481a2de7b2a7d02428ad93446ab166be7793fbb lolwut@noway.biz
env: HOOK_head_commit.timestamp=2013-03-12T08:14:29-07:00
`,
		``,
	},
	{
		"github-multi-sig-fail",
		"github-multi-sig-fail",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "f68df0375d7b03e3eb29b4cf9f9ec12e08f42ff8"},
		"application/json",
		`{
			"after":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
			"before":"17c497ccc7cca9c2f735aa07e9e3813060ce9a6a",
			"commits":[
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"c441029cf673f84c8b7db52d0a5944ee5c52ff89",
					"message":"Test",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T13:50:07-08:00",
					"url":"https://github.com/octokitty/testing/commit/c441029cf673f84c8b7db52d0a5944ee5c52ff89"
				},
				{
					"added":[

					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"36c5f2243ed24de58284a96f2a643bed8c028658",
					"message":"This is me testing the windows client.",
					"modified":[
						"README.md"
					],
					"removed":[

					],
					"timestamp":"2013-02-22T14:07:13-08:00",
					"url":"https://github.com/octokitty/testing/commit/36c5f2243ed24de58284a96f2a643bed8c028658"
				},
				{
					"added":[
						"words/madame-bovary.txt"
					],
					"author":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"committer":{
						"email":"lolwut@noway.biz",
						"name":"Garen Torikian",
						"username":"octokitty"
					},
					"distinct":true,
					"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
					"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
					"modified":[

					],
					"removed":[
						"madame-bovary.txt"
					],
					"timestamp":"2013-03-12T08:14:29-07:00",
					"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
				}
			],
			"compare":"https://github.com/octokitty/testing/compare/17c497ccc7cc...1481a2de7b2a",
			"created":false,
			"deleted":false,
			"forced":false,
			"head_commit":{
				"added":[
					"words/madame-bovary.txt"
				],
				"author":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"committer":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"distinct":true,
				"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
				"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
				"modified":[

				],
				"removed":[
					"madame-bovary.txt"
				],
				"timestamp":"2013-03-12T08:14:29-07:00",
				"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
			},
			"pusher":{
				"email":"lolwut@noway.biz",
				"name":"Garen Torikian"
			},
			"ref":"refs/heads/master",
			"repository":{
				"created_at":1332977768,
				"description":"",
				"fork":false,
				"forks":0,
				"has_downloads":true,
				"has_issues":true,
				"has_wiki":true,
				"homepage":"",
				"id":3860742,
				"language":"Ruby",
				"master_branch":"master",
				"name":"testing",
				"open_issues":2,
				"owner":{
					"email":"lolwut@noway.biz",
					"name":"octokitty"
				},
				"private":false,
				"pushed_at":1363295520,
				"size":2156,
				"stargazers":1,
				"url":"https://github.com/octokitty/testing",
				"watchers":1
			}
		}`,
		false,
		http.StatusInternalServerError,
		`Error occurred while evaluating hook rules.`,
		``,
	},
	{
		"bitbucket", // bitbucket sends their payload using uriencoded params.
		"bitbucket",
		nil,
		"POST",
		nil,
		"application/x-www-form-urlencoded",
		`payload={"canon_url": "https://bitbucket.org","commits": [{"author": "marcus","branch": "master","files": [{"file": "somefile.py","type": "modified"}],"message": "Added some more things to somefile.py\n","node": "620ade18607a","parents": ["702c70160afc"],"raw_author": "Marcus Bertrand <marcus@somedomain.com>","raw_node": "620ade18607ac42d872b568bb92acaa9a28620e9","revision": null,"size": -1,"timestamp": "2012-05-30 05:58:56","utctimestamp": "2014-11-07 15:19:02+00:00"}],"repository": {"absolute_url": "/webhook/testing/","fork": false,"is_private": true,"name": "Project X","owner": "marcus","scm": "git","slug": "project-x","website": "https://atlassian.com/"},"user": "marcus"}`,
		false,
		http.StatusOK,
		`success`,
		``,
	},
	{
		"gitlab",
		"gitlab",
		nil,
		"POST",
		map[string]string{"X-Gitlab-Event": "Push Hook"},
		"application/json",
		`{
			"object_kind": "push",
			"before": "95790bf891e76fee5e1747ab589903a6a1f80f22",
			"after": "da1560886d4f094c3e6c9ef40349f7d38b5d27d7",
			"ref": "refs/heads/master",
			"user_id": 4,
			"user_name": "John Smith",
			"user_email": "john@example.com",
			"project_id": 15,
			"repository": {
				"name": "Diaspora",
				"url": "git@example.com:mike/diasporadiaspora.git",
				"description": "",
				"homepage": "http://example.com/mike/diaspora",
				"git_http_url":"http://example.com/mike/diaspora.git",
				"git_ssh_url":"git@example.com:mike/diaspora.git",
				"visibility_level":0
			},
			"commits": [
				{
					"id": "b6568db1bc1dcd7f8b4d5a946b0b91f9dacd7327",
					"message": "Update Catalan translation to e38cb41.",
					"timestamp": "2011-12-12T14:27:31+02:00",
					"url": "http://example.com/mike/diaspora/commit/b6568db1bc1dcd7f8b4d5a946b0b91f9dacd7327",
					"author": {
						"name": "Jordi Mallach",
						"email": "jordi@softcatala.org"
					}
				},
				{
					"id": "da1560886d4f094c3e6c9ef40349f7d38b5d27d7",
					"message": "fixed readme",
					"timestamp": "2012-01-03T23:36:29+02:00",
					"url": "http://example.com/mike/diaspora/commit/da1560886d4f094c3e6c9ef40349f7d38b5d27d7",
					"author": {
						"name": "GitLab dev user",
						"email": "gitlabdev@dv6700.(none)"
					}
				}
			],
			"total_commits_count": 4
		}`,
		false,
		http.StatusOK,
		`arg: b6568db1bc1dcd7f8b4d5a946b0b91f9dacd7327 John Smith john@example.com
`,
		``,
	},
	{
		"xml",
		"xml",
		nil,
		"POST",
		map[string]string{"Content-Type": "application/xml"},
		"application/xml",
		`<app>
   <users>
     <user id="1" name="Jeff" />
     <user id="2" name="Sally" />
   </users>
   <messages>
     <message id="1" from_user="1" to_user="2">Hello!!</message>
   </messages>
</app>`,
		false,
		http.StatusOK,
		`success`,
		``,
	},
	{
		"txt-raw",
		"txt-raw",
		nil,
		"POST",
		map[string]string{"Content-Type": "text/plain"},
		"text/plain",
		`# FOO

blah
blah`,
		false,
		http.StatusOK,
		`# FOO

blah
blah`,
		``,
	},
	{
		"payload-json-array",
		"sendgrid",
		nil,
		"POST",
		nil,
		"application/json",
		`[
  {
    "email": "example@test.com",
    "timestamp": 1513299569,
    "smtp-id": "<14c5d75ce93.dfd.64b469@ismtpd-555>",
    "event": "processed",
    "category": "cat facts",
    "sg_event_id": "sg_event_id",
    "sg_message_id": "sg_message_id"
  }
]`,
		false,
		http.StatusOK,
		`success`,
		``,
	},
	{
		"slash-in-hook-id",
		"sendgrid/dir",
		nil,
		"POST",
		nil,
		"application/json",
		`[
  {
    "email": "example@test.com",
    "timestamp": 1513299569,
    "smtp-id": "<14c5d75ce93.dfd.64b469@ismtpd-555>",
    "event": "it worked!",
    "category": "cat facts",
    "sg_event_id": "sg_event_id",
    "sg_message_id": "sg_message_id"
  }
]`,
		false,
		http.StatusOK,
		`success`,
		``,
	},
	{
		"multipart",
		"plex",
		nil,
		"POST",
		nil,
		"multipart/form-data; boundary=xxx",
		`--xxx
Content-Disposition: form-data; name="payload"

{
   "event": "media.play",
   "user": true,
   "owner": true,
   "Account": {
      "id": 1,
      "thumb": "https://plex.tv/users/1022b120ffbaa/avatar?c=1465525047",
      "title": "elan"
   }
}

--xxx
Content-Disposition: form-data; name="thumb"; filename="thumb.jpg"
Content-Type: application/octet-stream
Content-Transfer-Encoding: binary

binary data
--xxx--`,
		false,
		http.StatusOK,
		`success`,
		``,
	},

	{
		"issue-471",
		"issue-471",
		nil,
		"POST",
		nil,
		"application/json",
		`{"exists": 1}`,
		false,
		http.StatusOK,
		`success`,
		``,
	},

	{
		"issue-471-and",
		"issue-471-and",
		nil,
		"POST",
		nil,
		"application/json",
		`{"exists": 1}`,
		false,
		http.StatusOK,
		`Hook rules were not satisfied.`,
		`parameter node not found`,
	},

	{
		"missing-cmd-arg", // missing head_commit.author.email
		"github",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "ab03955b9377f530aa298b1b6d273ae9a47e1e40"},
		"application/json",
		`{
			"head_commit":{
				"added":[
					"words/madame-bovary.txt"
				],
				"author":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"committer":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"distinct":true,
				"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
				"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
				"modified":[

				],
				"removed":[
					"madame-bovary.txt"
				],
				"timestamp":"2013-03-12T08:14:29-07:00",
				"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
			},
			"ref":"refs/heads/master"
		}`,
		false,
		http.StatusOK,
		`arg: 1481a2de7b2a7d02428ad93446ab166be7793fbb lolwut@noway.biz
env: HOOK_head_commit.timestamp=2013-03-12T08:14:29-07:00
`,
		``,
	},

	{
		"missing-env-arg", // missing head_commit.timestamp
		"github",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "2cf8b878cb6b74a25090a140fa4a474be04b97fa"},
		"application/json",
		`{
			"head_commit":{
				"added":[
					"words/madame-bovary.txt"
				],
				"author":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"committer":{
					"email":"lolwut@noway.biz",
					"name":"Garen Torikian",
					"username":"octokitty"
				},
				"distinct":true,
				"id":"1481a2de7b2a7d02428ad93446ab166be7793fbb",
				"message":"Rename madame-bovary.txt to words/madame-bovary.txt",
				"modified":[

				],
				"removed":[
					"madame-bovary.txt"
				],
				"url":"https://github.com/octokitty/testing/commit/1481a2de7b2a7d02428ad93446ab166be7793fbb"
			},
			"ref":"refs/heads/master"
		}`,
		false,
		http.StatusInternalServerError,
		`Error occurred while executing the hook's command. Please check your logs for more details.`,
		``,
	},

	{
		"empty-payload-signature", // allow empty payload signature validation
		"empty-payload-signature",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "33f9d709782f62b8b4a0178586c65ab098a39fe2"},
		"application/json",
		``,
		false,
		http.StatusOK,
		``,
		``,
	},

	{
		"request-source",
		"request-source",
		nil,
		"POST",
		map[string]string{"X-Hub-Signature": "33f9d709782f62b8b4a0178586c65ab098a39fe2"},
		"application/json",
		`{}`,
		true,
		http.StatusOK,
		`arg: POST 127.0.0.1:.*
`,
		``,
	},

	// test with disallowed global HTTP method
	{"global disallowed method", "bitbucket", []string{"Post "}, "GET", nil, `{}`, "application/json", false, http.StatusMethodNotAllowed, ``, ``},
	// test with disallowed HTTP method
	{"disallowed method", "github", nil, "Get", nil, `{}`, "application/json", false, http.StatusMethodNotAllowed, ``, ``},
	// test with custom return code
	{"empty payload", "github", nil, "POST", nil, "application/json", `{}`, false, http.StatusBadRequest, `Hook rules were not satisfied.`, ``},
	// test with custom invalid http code, should default to 200 OK
	{"empty payload", "bitbucket", nil, "POST", nil, "application/json", `{}`, false, http.StatusOK, `Hook rules were not satisfied.`, ``},
	// test with no configured http return code, should default to 200 OK
	{"empty payload", "gitlab", nil, "POST", nil, "application/json", `{}`, false, http.StatusOK, `Hook rules were not satisfied.`, ``},

	// test capturing command output
	{"don't capture output on success by default", "capture-command-output-on-success-not-by-default", nil, "POST", nil, "application/json", `{}`, false, http.StatusOK, ``, ``},
	{"capture output on success with flag set", "capture-command-output-on-success-yes-with-flag", nil, "POST", nil, "application/json", `{}`, false, http.StatusOK, `arg: exit=0
`, ``},
	{"don't capture output on error by default", "capture-command-output-on-error-not-by-default", nil, "POST", nil, "application/json", `{}`, false, http.StatusInternalServerError, `Error occurred while executing the hook's command. Please check your logs for more details.`, ``},
	{"capture output on error with extra flag set", "capture-command-output-on-error-yes-with-extra-flag", nil, "POST", nil, "application/json", `{}`, false, http.StatusInternalServerError, `arg: exit=1
`, ``},

	// Check logs
	{"static params should pass", "static-params-ok", nil, "POST", nil, "application/json", `{}`, false, http.StatusOK, "arg: passed\n", `(?s)command output: arg: passed`},
	{"command with space logs warning", "warn-on-space", nil, "POST", nil, "application/json", `{}`, false, http.StatusInternalServerError, "Error occurred while executing the hook's command. Please check your logs for more details.", `(?s)error in exec:.*use 'pass[-]arguments[-]to[-]command' to specify args`},
	{"unsupported content type error", "github", nil, "POST", map[string]string{"Content-Type": "nonexistent/format"}, "application/json", `{}`, false, http.StatusBadRequest, `Hook rules were not satisfied.`, `(?s)error parsing body payload due to unsupported content type header:`},
}

// buffer provides a concurrency-safe bytes.Buffer to tests above.
type buffer struct {
	b bytes.Buffer
	m sync.Mutex
}

func (b *buffer) Read(p []byte) (n int, err error) {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.Read(p)
}

func (b *buffer) Write(p []byte) (n int, err error) {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.String()
}

func (b *buffer) Reset() {
	b.m.Lock()
	defer b.m.Unlock()
	b.b.Reset()
}

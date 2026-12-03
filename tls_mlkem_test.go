//go:build go1.24

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tlsKeyExchangeTests lists client key exchange groups that a webhook started
// with -secure must accept. tls_mlkem_go126_test.go adds the Go 1.26 hybrids.
var tlsKeyExchangeTests = []tls.CurveID{
	tls.X25519MLKEM768,
	tls.X25519,
	tls.CurveP256,
	tls.CurveP384,
	tls.CurveP521,
}

func TestSecureKeyExchange(t *testing.T) {
	webhook, cleanupWebhookFn := buildWebhook(t)
	defer cleanupWebhookFn()

	dir := t.TempDir()
	certPath, keyPath, pool := writeTestCert(t, dir)
	hooksPath := filepath.Join(dir, "hooks.json")
	if err := os.WriteFile(hooksPath, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}

	ip, port := serverAddress(t)
	authority := net.JoinHostPort(ip, port)

	cmd := exec.Command(webhook, "-secure", "-nopanic",
		"-cert="+certPath, "-key="+keyPath, "-hooks="+hooksPath,
		"-ip="+ip, "-port="+port)
	// Drop any GODEBUG from the caller so the binary's own defaults are tested.
	for _, v := range webhookEnv() {
		if !strings.HasPrefix(v, "GODEBUG=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start webhook: %s", err)
	}
	defer killAndWait(cmd)

	dial := func(curve tls.CurveID) (tls.ConnectionState, error) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", authority, &tls.Config{
			RootCAs:          pool,
			ServerName:       "localhost",
			MinVersion:       tls.VersionTLS13,
			CurvePreferences: []tls.CurveID{curve},
		})
		if err != nil {
			return tls.ConnectionState{}, err
		}
		defer conn.Close()
		return conn.ConnectionState(), nil
	}

	// Wait until the server is up, using a group every Go version accepts.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := dial(tls.CurveP256)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server failed to start: %v", err)
		}
		time.Sleep(pollInterval)
	}

	for _, curve := range tlsKeyExchangeTests {
		t.Run(curve.String(), func(t *testing.T) {
			if _, err := dial(curve); err != nil {
				t.Errorf("TLS 1.3 handshake offering only %s failed: %v", curve, err)
			}
		})
	}
}

// writeTestCert writes a self-signed ECDSA P-256 certificate for localhost
// and its key to dir, and returns their paths and a pool trusting it.
func writeTestCert(t *testing.T, dir string) (certPath, keyPath string, pool *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}

	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return certPath, keyPath, pool
}

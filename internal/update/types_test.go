package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
)

func TestLocalTypeChangeAndRollback(t *testing.T) {
	binary := buildIdentityFixture(t)
	raw, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"implicit", "missing-force", "missing-type", "missing-validator", "invalid-config", "forced"} {
		t.Run(scenario, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "installed.exe")
			if err := os.WriteFile(target, raw, 0755); err != nil {
				t.Fatal(err)
			}
			canonical, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("WEBHOOK_PROBE_TARGET", canonical)
			old := buildinfo.Current("1.2.3")
			old.BinaryType = buildinfo.TypeFull
			next := old
			next.BinaryType = "hub"
			t.Setenv("WEBHOOK_PROBE_TARGET_JSON", identityJSON(t, old))
			t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, next))
			o := TypeChangeOptions{BinaryType: "hub", ForceTypeChange: true}
			switch scenario {
			case "implicit":
				o = TypeChangeOptions{}
			case "missing-force":
				o.ForceTypeChange = false
			case "missing-type":
				o.BinaryType = ""
			case "invalid-config":
				o.ValidateTypeChange = func(string, string) error { return errors.New("invalid deployment") }
			case "forced":
				o.ValidateTypeChange = func(candidate, kind string) error {
					if candidate == canonical || kind != "hub" {
						return errors.New("wrong validation context")
					}
					return nil
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			state, err := ApplyLocal(context.Background(), binary, target, stateDir, o)
			if scenario != "forced" {
				if err == nil {
					t.Fatal("unauthorized type change accepted")
				}
				if _, err := os.Stat(canonical + ".previous"); !os.IsNotExist(err) {
					t.Fatal("rejected change altered backup")
				}
				return
			}
			if err != nil || state.CurrentType != "full" || state.InstalledType != "hub" || state.CurrentVersion != state.InstalledVersion {
				t.Fatalf("state=%+v err=%v", state, err)
			}
			stored, err := readState(stateDir)
			if err != nil || stored.CurrentType != "full" || stored.InstalledType != "hub" {
				t.Fatalf("stored=%+v err=%v", stored, err)
			}
			// A modified backup identity must be rejected, without committing rollback state.
			t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, next))
			if _, err := Rollback(target, stateDir); err == nil {
				t.Fatal("wrong-type backup accepted")
			}
			t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, old))
			restored, err := Rollback(target, stateDir)
			if err != nil || restored.CurrentType != "full" || restored.RolledBackAt.IsZero() {
				t.Fatalf("rollback=%+v err=%v", restored, err)
			}
		})
	}
}

func typedArchive(t *testing.T, kind string, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gz)
	root := "webhook-"
	if kind != "full" {
		root += kind + "-"
	}
	root += runtime.GOOS + "-" + runtime.GOARCH
	name := "webhook"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := writer.WriteHeader(&tar.Header{Name: root + "/" + name, Mode: 0755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestSignedTypedUpdatesPreserveOrForceType(t *testing.T) {
	binary := buildIdentityFixture(t)
	raw, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"preserve-hub", "same-version-force", "missing-type", "candidate-mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			current, next := "hub", "hub"
			version := "1.2.4"
			o := TypeChangeOptions{}
			if scenario == "same-version-force" {
				current = "full"
				version = "1.2.3"
				o = TypeChangeOptions{BinaryType: "hub", ForceTypeChange: true, ValidateTypeChange: func(string, string) error { return nil }}
			}
			if scenario == "candidate-mismatch" {
				current = "full"
				next = "agent"
			}
			target := filepath.Join(t.TempDir(), "installed.exe")
			if err := os.WriteFile(target, raw, 0755); err != nil {
				t.Fatal(err)
			}
			canonical, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal(err)
			}
			old := buildinfo.Current("1.2.3")
			old.BinaryType = current
			candidate := buildinfo.Current(version)
			candidate.BinaryType = next
			t.Setenv("WEBHOOK_PROBE_TARGET", canonical)
			t.Setenv("WEBHOOK_PROBE_TARGET_JSON", identityJSON(t, old))
			t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, candidate))
			manifest := Manifest{SchemaVersion: 2, Version: "v" + version}
			archives := map[string][]byte{}
			for _, kind := range []string{"full", "hub"} {
				if scenario == "missing-type" && kind == "hub" {
					continue
				}
				archive := typedArchive(t, kind, raw)
				digest := sha256.Sum256(archive)
				name := "webhook-"
				if kind != "full" {
					name += kind + "-"
				}
				name += runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
				archives[name] = archive
				manifest.Assets = append(manifest.Assets, Asset{BinaryType: kind, OS: runtime.GOOS, Arch: runtime.GOARCH, Name: name, Size: int64(len(archive)), SHA256: hex.EncodeToString(digest[:])})
			}
			data, _ := json.Marshal(manifest)
			pub, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			signature := base64.StdEncoding.EncodeToString(ed25519.Sign(key, data))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				name := filepath.Base(r.URL.Path)
				switch name {
				case typedManifestName:
					_, _ = w.Write(data)
				case typedManifestName + ".sig":
					_, _ = w.Write([]byte(signature))
				default:
					if archive, ok := archives[name]; ok {
						_, _ = w.Write(archive)
					} else {
						http.NotFound(w, r)
					}
				}
			}))
			defer server.Close()
			client := Client{Repository: DefaultRepository, Version: "0.0.1", PublicKey: base64.StdEncoding.EncodeToString(pub), BaseURL: server.URL, HTTPClient: server.Client()}
			state, err := client.Apply(context.Background(), ApplyOptions{TypeChangeOptions: o, Target: target, StateDir: t.TempDir()})
			if scenario == "missing-type" || scenario == "candidate-mismatch" {
				if err == nil {
					t.Fatal("invalid typed update accepted")
				}
				if _, err := os.Stat(canonical + ".previous"); !os.IsNotExist(err) {
					t.Fatal("invalid update modified backup")
				}
				return
			}
			if err != nil || state.CurrentType != current || state.InstalledType != "hub" || state.CurrentVersion != "1.2.3" {
				t.Fatalf("state=%+v err=%v", state, err)
			}
		})
	}
}

func TestTypedManifestNoDowngrade(t *testing.T) {
	for _, status := range []int{200, 500} {
		legacyCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, typedManifestName) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"schemaVersion":99}`))
				return
			}
			legacyCalls++
			http.NotFound(w, r)
		}))
		client := Client{Repository: DefaultRepository, Version: "1.2.3", BaseURL: server.URL, HTTPClient: server.Client()}
		if _, err := client.Check(context.Background(), ""); err == nil || legacyCalls != 0 {
			t.Fatalf("status=%d err=%v legacyCalls=%d", status, err, legacyCalls)
		}
		server.Close()
	}
}

func TestConcurrentUpdateEntrypointsShareTargetLock(t *testing.T) {
	binary := buildIdentityFixture(t)
	raw, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "installed.exe")
	if err := os.WriteFile(target, raw, 0755); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	old := buildinfo.Current("1.2.3")
	old.BinaryType = buildinfo.TypeFull
	next := old
	next.BinaryType = "hub"
	t.Setenv("WEBHOOK_PROBE_TARGET", canonical)
	t.Setenv("WEBHOOK_PROBE_TARGET_JSON", identityJSON(t, old))
	t.Setenv("WEBHOOK_PROBE_JSON", identityJSON(t, next))
	entered, proceed, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	o := TypeChangeOptions{BinaryType: "hub", ForceTypeChange: true, ValidateTypeChange: func(string, string) error {
		close(entered)
		<-proceed
		return nil
	}}
	stateDir := t.TempDir()
	go func() {
		_, err := ApplyLocal(context.Background(), binary, target, stateDir, o)
		done <- err
	}()
	defer func() {
		close(proceed)
		if err := <-done; err != nil {
			t.Errorf("first update failed: %v", err)
		}
		if _, err := os.Stat(canonical + ".update.lock"); !os.IsNotExist(err) {
			t.Error("target lock was not released")
		}
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first update did not reach validation")
	}
	assertLocked := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "acquire update lock") {
			t.Fatalf("concurrent operation bypassed target lock: %v", err)
		}
	}
	_, err = ApplyLocal(context.Background(), binary, target, t.TempDir(), o)
	assertLocked(err)
	client := Client{}
	_, err = client.Apply(context.Background(), ApplyOptions{Target: target, StateDir: t.TempDir(), AllowUnsigned: true})
	assertLocked(err)
	_, err = Rollback(target, stateDir)
	assertLocked(err)
	if _, err := os.Stat(canonical + ".previous"); !os.IsNotExist(err) {
		t.Fatal("concurrent operation changed backup")
	}
}

func TestManifestTypeValidation(t *testing.T) {
	asset := Asset{BinaryType: "hub", OS: runtime.GOOS, Arch: runtime.GOARCH, Name: "hub.tar.gz", Size: 1, SHA256: strings.Repeat("0", 64)}
	for _, scenario := range []string{"valid", "missing", "unknown", "duplicate", "legacy"} {
		manifest := Manifest{SchemaVersion: 2, Version: "1.2.3", Assets: []Asset{asset}}
		switch scenario {
		case "missing":
			manifest.Assets[0].BinaryType = ""
		case "unknown":
			manifest.Assets[0].BinaryType = "unknown"
		case "duplicate":
			manifest.Assets = append(manifest.Assets, asset)
		case "legacy":
			manifest.SchemaVersion = 1
		}
		if err := validateManifest(manifest); (err == nil) != (scenario == "valid") {
			t.Fatalf("scenario=%s err=%v", scenario, err)
		}
	}
}

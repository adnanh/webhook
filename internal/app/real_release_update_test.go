//go:build releaseintegration && !webhook && !hub && !agent

package app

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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
	webhookupdate "github.com/xtulnx/webhook/internal/update"
)

type releaseTestTransport func(*http.Request) (*http.Response, error)

func readReleaseTestState(directory string) (webhookupdate.State, error) {
	var state webhookupdate.State
	raw, err := os.ReadFile(filepath.Join(directory, ".webhook-update.json"))
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(raw, &state)
	return state, err
}

func (f releaseTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// This acceptance suite builds production archives twice, never identity mocks.
// Run explicitly with -tags releaseintegration; Python 3 is required.
func TestRealReleaseUpdates(t *testing.T) {
	python := ""
	pythonNames := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		pythonNames = []string{"python", "python3"}
	}
	for _, name := range pythonNames {
		if path, err := exec.LookPath(name); err == nil {
			python = path
			break
		}
	}
	if python == "" {
		t.Fatal("real release acceptance requires Python 3")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.StdEncoding.EncodeToString(pub)
	roles := []string{"full", "webhook", "hub", "agent"}
	runRelease := func(args ...string) {
		t.Helper()
		cmd := exec.Command(python, append([]string{filepath.Join(root, "scripts/release.py")}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("release %v: %v\n%s", args, err, out)
		}
	}
	type release struct {
		files    map[string][]byte
		binaries map[string]string
		manifest webhookupdate.Manifest
	}
	build := func(version string) release {
		t.Helper()
		out := t.TempDir()
		goBinary := filepath.Join(runtime.GOROOT(), "bin", "go")
		if runtime.GOOS == "windows" {
			goBinary += ".exe"
		}
		goTool := strconv.Quote(filepath.ToSlash(goBinary))
		runRelease("build", "--output", out, "--os", runtime.GOOS, "--arch", runtime.GOARCH, "--go", goTool, "--version", version, "--public-key", public, "--ldflags=-s -w")
		runRelease("manifest", "--output", out, "--os", runtime.GOOS, "--arch", runtime.GOARCH, "--version", "v"+version, "--commit", "local-fixture", "--repository", buildinfo.Repository)
		r := release{files: map[string][]byte{}, binaries: map[string]string{}}
		for _, name := range []string{"update-manifest.json", "update-manifest-v2.json"} {
			raw, err := os.ReadFile(filepath.Join(out, name))
			if err != nil {
				t.Fatal(err)
			}
			r.files[name] = raw
			r.files[name+".sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw)))
		}
		if err := json.Unmarshal(r.files["update-manifest-v2.json"], &r.manifest); err != nil {
			t.Fatal(err)
		}
		for _, asset := range r.manifest.Assets {
			raw, err := os.ReadFile(filepath.Join(out, asset.Name))
			if err != nil {
				t.Fatal(err)
			}
			r.files[asset.Name] = raw
			gz, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			tr := tar.NewReader(gz)
			name := "webhook"
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			wanted := strings.TrimSuffix(asset.Name, ".tar.gz") + "/" + name
			found := false
			for {
				h, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if h.Name != wanted {
					continue
				}
				binary := filepath.Join(t.TempDir(), name)
				data, err := io.ReadAll(tr)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(binary, data, 0755); err != nil {
					t.Fatal(err)
				}
				r.binaries[asset.BinaryType] = binary
				found = true
				break
			}
			gz.Close()
			if !found {
				t.Fatalf("archive missing %s", wanted)
			}
		}
		return r
	}
	old, next := build("10.1.0"), build("10.1.1")
	identity := func(path, kind, version string) {
		t.Helper()
		info, err := webhookupdate.ReadIdentity(context.Background(), path)
		if err != nil || info.BinaryType != kind || info.Version != version || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
			t.Fatalf("identity=%+v err=%v, want %s/%s", info, err, kind, version)
		}
	}
	target := func(kind string) string {
		t.Helper()
		raw, err := os.ReadFile(old.binaries[kind])
		if err != nil {
			t.Fatal(err)
		}
		name := "installed"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, raw, 0755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rejected := func(path, state string, before []byte) {
		t.Helper()
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("rejected update changed target", err)
		}
		if _, err := os.Stat(path + ".previous"); !os.IsNotExist(err) {
			t.Fatal("rejected update wrote backup", err)
		}
		if _, err := readReleaseTestState(state); !os.IsNotExist(err) {
			t.Fatal("rejected update wrote state", err)
		}
	}
	cli := func(binary string, success bool, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = t.TempDir()
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil || (err == nil) != success {
			t.Fatalf("CLI %v: %v timeout=%v\n%s", args, err, ctx.Err(), out)
		}
	}
	var served atomic.Value
	served.Store(next.files)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/releases/download/v10.1.1/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		if raw, ok := served.Load().(map[string][]byte)[strings.TrimPrefix(r.URL.Path, prefix)]; ok {
			w.Write(raw)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	address, _ := url.Parse(server.URL)
	savedTransport, savedKey := http.DefaultTransport, updateManifestPublicKey
	defer func() { http.DefaultTransport = savedTransport; updateManifestPublicKey = savedKey }()
	updateManifestPublicKey = public
	// Only expected release requests are redirected. Any other destination is
	// rejected locally so these CLI paths cannot reach GitHub or production.
	http.DefaultTransport = releaseTestTransport(func(r *http.Request) (*http.Response, error) {
		prefix := "/" + buildinfo.Repository + "/releases/download/"
		if r.URL.Host != "github.com" || !strings.HasPrefix(r.URL.Path, prefix) {
			return nil, fmt.Errorf("offline release test blocked %s", r.URL)
		}
		clone := r.Clone(r.Context())
		u := *r.URL
		u.Scheme = address.Scheme
		u.Host = address.Host
		u.Path = strings.TrimPrefix(u.Path, "/"+buildinfo.Repository)
		clone.URL = &u
		return server.Client().Transport.RoundTrip(clone)
	})
	online := func(path, state string) error {
		t.Helper()
		var out, errs bytes.Buffer
		code := runUpdateApply([]string{"--version", "v10.1.1", "--target", path, "--state-dir", state, "--yes"}, strings.NewReader(""), &out, &errs)
		if code != 0 {
			return fmt.Errorf("exit=%d %s %s", code, &out, &errs)
		}
		return nil
	}
	for _, kind := range roles {
		t.Run("online-and-rollback/"+kind, func(t *testing.T) {
			served.Store(next.files)
			path, state := target(kind), t.TempDir()
			if err := online(path, state); err != nil {
				t.Fatal(err)
			}
			identity(path, kind, "10.1.1")
			s, err := readReleaseTestState(state)
			if err != nil || s.CurrentType != kind || s.InstalledType != kind || s.CurrentVersion != "10.1.0" || s.InstalledVersion != "v10.1.1" {
				t.Fatalf("state=%+v err=%v", s, err)
			}
			identity(path+".previous", kind, "10.1.0")
			if _, err := webhookupdate.Rollback(path, state); err != nil {
				t.Fatal(err)
			}
			identity(path, kind, "10.1.0")
		})
	}
	for _, kind := range roles {
		t.Run("self-and-cli-rollback/"+kind, func(t *testing.T) {
			path, state := target(kind), t.TempDir()
			cli(next.binaries[kind], true, "update", "apply", "--self", "--target", path, "--state-dir", state, "--yes")
			identity(path, kind, "10.1.1")
			cli(next.binaries[kind], true, "update", "rollback", "--target", path, "--state-dir", state)
			identity(path, kind, "10.1.0")
		})
	}
	for _, from := range roles {
		for _, to := range roles {
			if from == to {
				continue
			}
			t.Run("same-version-switch/"+from+"-to-"+to, func(t *testing.T) {
				path, state := target(from), t.TempDir()
				before, _ := os.ReadFile(path)
				dir := t.TempDir()
				hooks := filepath.Join(dir, "hooks.json")
				if err := os.WriteFile(hooks, []byte("[]"), 0600); err != nil {
					t.Fatal(err)
				}
				config := fmt.Sprintf("hooks: [%q]\nnopanic: true\n", hooks)
				if to == "hub" {
					config = "network:\n  mode: hub\n  hub:\n    nodes:\n      - id: node\n        token: " + strings.Repeat("x", 32) + "\n        services: [webhook]\n"
				}
				if to == "agent" {
					config += "network:\n  mode: agent\n  agent:\n    id: node\n    server: ws://127.0.0.1:1\n    token: " + strings.Repeat("x", 32) + "\n"
				}
				cfg := filepath.Join(dir, "service.yaml")
				if err := os.WriteFile(cfg, []byte(config), 0600); err != nil {
					t.Fatal(err)
				}
				argv, _ := json.Marshal([]string{"-c", cfg, "-shutdown-timeout", "0"})
				argvPath := filepath.Join(dir, "argv.json")
				if err := os.WriteFile(argvPath, argv, 0600); err != nil {
					t.Fatal(err)
				}
				base := []string{"update", "apply", "--file", old.binaries[to], "--target", path, "--state-dir", state, "--type", to, "--yes"}
				cli(next.binaries["agent"], false, base...)
				rejected(path, state, before)
				forced := append(append([]string{}, base...), "--force-type-change", "--migration-config", cfg, "--working-directory", dir)
				cli(next.binaries["agent"], false, forced...)
				rejected(path, state, before)
				if from == "full" && to == "hub" {
					invalid := filepath.Join(dir, "invalid.yaml")
					if err := os.WriteFile(invalid, []byte("unknown: fixture\n"), 0600); err != nil {
						t.Fatal(err)
					}
					badArgs, _ := json.Marshal([]string{"-c", invalid})
					badArgPath := filepath.Join(dir, "invalid-argv.json")
					if err := os.WriteFile(badArgPath, badArgs, 0600); err != nil {
						t.Fatal(err)
					}
					bad := append(append([]string{}, base...), "--force-type-change", "--migration-config", invalid, "--working-directory", dir, "--service-args", badArgPath)
					cli(next.binaries["agent"], false, bad...)
					rejected(path, state, before)
				}
				cli(next.binaries["agent"], true, append(forced, "--service-args", argvPath)...)
				identity(path, to, "10.1.0")
				s, err := readReleaseTestState(state)
				if err != nil || s.CurrentType != from || s.InstalledType != to || s.CurrentVersion != s.InstalledVersion {
					t.Fatalf("switch state=%+v err=%v", s, err)
				}
				cli(next.binaries["agent"], true, "update", "rollback", "--target", path, "--state-dir", state)
				identity(path, from, "10.1.0")
				if raw, _ := os.ReadFile(cfg); string(raw) != config {
					t.Fatal("migration rewrote configuration")
				}
				if raw, _ := os.ReadFile(argvPath); !bytes.Equal(raw, argv) {
					t.Fatal("migration rewrote service argv")
				}
			})
		}
	}
	cloneFiles := func() map[string][]byte {
		m := map[string][]byte{}
		for k, v := range next.files {
			m[k] = v
		}
		return m
	}
	sign := func(files map[string][]byte, m webhookupdate.Manifest) {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		files["update-manifest-v2.json"] = raw
		files["update-manifest-v2.json.sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw)))
	}
	for _, scenario := range []string{"missing-agent", "bad-signature", "bad-archive-hash", "wrong-real-type", "wrong-real-version"} {
		t.Run("reject/"+scenario, func(t *testing.T) {
			files := cloneFiles()
			m := next.manifest
			m.Assets = append([]webhookupdate.Asset(nil), m.Assets...)
			index := -1
			for i, a := range m.Assets {
				if a.BinaryType == "agent" {
					index = i
					break
				}
			}
			if index < 0 {
				t.Fatal("missing fixture Agent asset")
			}
			asset := &m.Assets[index]
			switch scenario {
			case "missing-agent":
				m.Assets = append(m.Assets[:index], m.Assets[index+1:]...)
				sign(files, m)
			case "bad-signature":
				sig := ed25519.Sign(private, files["update-manifest-v2.json"])
				sig[0] ^= 1
				files["update-manifest-v2.json.sig"] = []byte(base64.StdEncoding.EncodeToString(sig))
			case "bad-archive-hash":
				raw := append([]byte(nil), files[asset.Name]...)
				// Change only the gzip timestamp: decompression and executable
				// identity remain valid, isolating checksum rejection.
				raw[4] ^= 1
				valid, err := gzip.NewReader(bytes.NewReader(raw))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, valid); err != nil {
					t.Fatal(err)
				}
				valid.Close()
				files[asset.Name] = raw
			default:
				source := next.binaries["full"]
				if scenario == "wrong-real-version" {
					source = old.binaries["agent"]
				}
				raw, err := os.ReadFile(source)
				if err != nil {
					t.Fatal(err)
				}
				var packed bytes.Buffer
				gz := gzip.NewWriter(&packed)
				tw := tar.NewWriter(gz)
				name := "webhook"
				if runtime.GOOS == "windows" {
					name += ".exe"
				}
				if err := tw.WriteHeader(&tar.Header{Name: strings.TrimSuffix(asset.Name, ".tar.gz") + "/" + name, Size: int64(len(raw)), Mode: 0755}); err != nil {
					t.Fatal(err)
				}
				if _, err := tw.Write(raw); err != nil {
					t.Fatal(err)
				}
				if err := tw.Close(); err != nil {
					t.Fatal(err)
				}
				if err := gz.Close(); err != nil {
					t.Fatal(err)
				}
				files[asset.Name] = packed.Bytes()
				hash := sha256.Sum256(packed.Bytes())
				asset.Size = int64(packed.Len())
				asset.SHA256 = hex.EncodeToString(hash[:])
				sign(files, m)
			}
			served.Store(files)
			kind := "agent"
			if scenario == "bad-signature" {
				kind = "full"
			}
			path, state := target(kind), t.TempDir()
			before, _ := os.ReadFile(path)
			if err := online(path, state); err == nil {
				t.Fatal("invalid release accepted")
			}
			rejected(path, state, before)
		})
	}
	t.Run("legacy-full-fallback", func(t *testing.T) {
		files := cloneFiles()
		delete(files, "update-manifest-v2.json")
		delete(files, "update-manifest-v2.json.sig")
		served.Store(files)
		path, state := target("full"), t.TempDir()
		if err := online(path, state); err != nil {
			t.Fatal(err)
		}
		identity(path, "full", "10.1.1")
		path, state = target("agent"), t.TempDir()
		before, _ := os.ReadFile(path)
		if err := online(path, state); err == nil {
			t.Fatal("legacy full asset substituted for Agent")
		}
		rejected(path, state, before)
	})
}

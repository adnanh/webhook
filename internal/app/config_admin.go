//go:build !hub && !agent

package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/mux"
)

const configAdminBase = "/admin"

type configAdmin struct {
	mu        sync.Mutex
	path      string
	directory string
	token     string
	limiter   adminLoginLimiter
}

// HTTP Shutdown waits over five seconds before treating a preconnection as
// idle. Close sockets which have not entered a handler before starting our
// five-second graceful shutdown, while preserving active configuration writes.
type configAdminConnections struct {
	mu       sync.Mutex
	pending  map[net.Conn]struct{}
	stopping bool
}

func (c *configAdminConnections) state(conn net.Conn, state http.ConnState) {
	c.mu.Lock()
	reject := state == http.StateNew && c.stopping
	if state == http.StateNew && !reject {
		if c.pending == nil {
			c.pending = make(map[net.Conn]struct{})
		}
		c.pending[conn] = struct{}{}
	} else {
		delete(c.pending, conn)
	}
	c.mu.Unlock()
	if reject {
		_ = conn.Close()
	}
}

func (c *configAdminConnections) closeNew() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopping = true
	for conn := range c.pending {
		// Keep the state transition serialized until the socket is closed:
		// it must not become an active handler between selection and Close.
		_ = conn.Close()
	}
	clear(c.pending)
}

func runConfigAdminCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("webhook config admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	setCommandHelp(fs, "临时启动本机配置后台，编辑已有总配置及 Hook 文件；不启用业务监听、组网、运行控制通道或 Hook 执行。")
	config := fs.String("config", "", "待编辑的已有 YAML/JSON 总配置（必填）")
	listen := fs.String("listen", "127.0.0.1:0", "临时监听地址，只接受回环 IP；0 自动选择空闲端口")
	directory := fs.String("working-directory", "", "Hook 相对路径的基准目录，默认当前工作目录")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *config == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "需要 --config 指定已有总配置")
		return 2
	}
	if err := validateConfigAdminListen(*listen); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	path, err := filepath.Abs(*config)
	if err != nil {
		return fail(err)
	}
	// Pin the parent directory while continuing to reject a symlink target.
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return fail(err)
	}
	path = filepath.Join(parent, filepath.Base(path))
	base := *directory
	if base == "" {
		base, err = os.Getwd()
	} else {
		base, err = filepath.Abs(base)
	}
	if err != nil {
		return fail(err)
	}
	if info, err := os.Stat(base); err != nil || !info.IsDir() {
		return fail(errors.New("working-directory 必须是可访问的目录"))
	}
	if _, err := readConfigurationSnapshot(path); err != nil {
		return fail(err)
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return fail(err)
	}
	var signingKey [32]byte
	if _, err := rand.Read(signingKey[:]); err != nil {
		return fail(err)
	}
	s := &configAdmin{path: path, directory: base, token: hex.EncodeToString(key[:])}
	// Do not loadConfigFile: none of the edited service's settings may take effect
	// in this temporary process, including authentication, listeners and hooks.
	savedAuth := currentAdminAuth
	currentAdminAuth = &adminAuthConfig{basePath: configAdminBase, jwtSecret: signingKey[:], sessionTTL: 4 * time.Hour}
	defer func() { currentAdminAuth = savedAuth }()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fail(err)
	}
	defer ln.Close()
	connections := &configAdminConnections{}
	server := &http.Server{Handler: s.handler(ln.Addr().String()), ConnState: connections.state, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, configAdminTerminateSignal())
	defer stop()
	fmt.Fprintf(stdout, "配置后台：http://%s%s/\n临时访问令牌：%s\n总配置：%s\nHook 路径基准：%s\n仅编辑文件，不执行 Hook 或启动业务服务；Ctrl+C 退出。\n", ln.Addr(), configAdminBase, s.token, path, base)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return fail(err)
		}
	case <-ctx.Done():
		connections.closeNew()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return fail(err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return fail(err)
		}
	}
	return 0
}

func validateConfigAdminListen(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("listen 必须是回环 IP 地址，例如 127.0.0.1:0 或 [::1]:0")
	}
	return nil
}

func (s *configAdmin) handler(host string) http.Handler {
	r := mux.NewRouter()
	r.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, configAdminBase+"/", http.StatusSeeOther)
	}).Methods(http.MethodGet)
	page := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := adminIndexTemplate.Execute(w, adminUIData{BasePath: configAdminBase, ConfigurationOnly: true}); err != nil {
			http.Error(w, "admin UI render failed", http.StatusInternalServerError)
		}
	}
	r.HandleFunc(configAdminBase, page).Methods(http.MethodGet)
	r.HandleFunc(configAdminBase+"/", page).Methods(http.MethodGet)
	r.PathPrefix(configAdminBase + "/assets/").Handler(http.StripPrefix(configAdminBase+"/", adminStaticHandler())).Methods(http.MethodGet)
	r.HandleFunc(configAdminBase+"/api/auth/login", s.login).Methods(http.MethodPost)
	r.HandleFunc(configAdminBase+"/api/auth/logout", adminLogoutHandler).Methods(http.MethodPost)
	r.HandleFunc(configAdminBase+"/api/config", adminRequireAuth(s.hookState)).Methods(http.MethodGet)
	r.HandleFunc(configAdminBase+"/api/service-config", adminRequireAuth(s.configuration)).Methods(http.MethodGet, http.MethodPut)
	r.HandleFunc(configAdminBase+"/api/service-config/preview", adminRequireAuth(s.previewConfiguration)).Methods(http.MethodPost)
	r.HandleFunc(configAdminBase+"/api/hooks", adminRequireAuth(s.hooks)).Methods(http.MethodPost, http.MethodPut, http.MethodDelete)
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// A loopback listener must also reject browser requests addressed to a
		// different Host, and cross-origin writes to its configuration APIs.
		if request.Host != host || (request.Header.Get("Origin") != "" && request.Header.Get("Origin") != "http://"+host) {
			writeAdminError(w, http.StatusForbidden, "仅允许通过终端显示的本机地址访问")
			return
		}
		r.ServeHTTP(w, request)
	})
}

func (s *configAdmin) login(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !s.limiter.allow(host, time.Now(), 10) {
		w.Header().Set("Retry-After", "60")
		writeAdminError(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	var request adminLoginRequest
	if err := decodeConfigurationRequest(w, r, 4096, &request); err != nil {
		return
	}
	if subtle.ConstantTimeCompare([]byte(request.Code), []byte(s.token)) != 1 {
		writeAdminError(w, http.StatusUnauthorized, "临时访问令牌无效")
		return
	}
	token, err := signAdminJWT(time.Now())
	if err != nil {
		writeAdminError(w, http.StatusInternalServerError, "无法创建临时会话")
		return
	}
	setAdminTokenCookie(w, token)
	writeAdminJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func decodeConfigurationRequest(w http.ResponseWriter, r *http.Request, limit int64, target interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(target)
	if err == nil {
		if trailing := decoder.Decode(new(interface{})); trailing != io.EOF {
			err = trailing
			if err == nil {
				err = errors.New("trailing data")
			}
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAdminError(w, http.StatusRequestEntityTooLarge, "配置请求过大")
		} else {
			writeAdminError(w, http.StatusBadRequest, "配置请求格式无效")
		}
	}
	return err
}

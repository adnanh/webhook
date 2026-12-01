package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
	"github.com/xtulnx/webhook/internal/pidfile"
)

var (
	version = buildinfo.Version
)

var (
	ip                 = flag.String("ip", "0.0.0.0", "Webhook 服务监听的 IP 地址")
	port               = flag.Int("port", 9000, "Webhook 服务监听的端口")
	verbose            = flag.Bool("verbose", false, "输出详细日志")
	logPath            = flag.String("logfile", "", "将日志写入指定文件，并自动开启详细日志")
	debug              = flag.Bool("debug", false, "输出调试日志")
	statusURLPrefix    = flag.String("status-path", "status", "服务状态接口的 URL 路径")
	secure             = flag.Bool("secure", false, "使用 HTTPS 提供服务")
	cert               = flag.String("cert", "cert.pem", "HTTPS 证书的 PEM 文件路径")
	key                = flag.String("key", "key.pem", "HTTPS 证书私钥的 PEM 文件路径")
	justDisplayVersion = flag.Bool("version", false, "显示 Webhook 版本后退出")
	displayBuildInfo   = flag.Bool("build-info", false, "以 JSON 输出构建身份后退出，不启动服务")
	justListCiphers    = flag.Bool("list-cipher-suites", false, "列出可用的 TLS 加密套件")
	tlsMinVersion      = flag.String("tls-min-version", "1.2", "最低 TLS 版本（1.0、1.1、1.2、1.3）")
	tlsCipherSuites    = flag.String("cipher-suites", "", "允许使用的 TLS 加密套件，多个值用逗号分隔")
	useXRequestID      = flag.Bool("x-request-id", false, "优先使用请求头 X-Request-Id 作为请求标识")
	xRequestIDLimit    = flag.Int("x-request-id-limit", 0, "请求头 X-Request-Id 的最大长度，超出时截断；0 表示不限制")
	pidPath            = flag.String("pidfile", "", "在指定路径创建 PID 文件")
	realIPHeader       = flag.String("real-ip-header", "", "从可信反向代理的指定请求头提取客户端真实 IP（例如 X-Real-IP）")
	trustedProxies     = flag.String("trusted-proxies", "", "可信代理的 IP 或 CIDR，多个值用逗号分隔；real-ip-header 仅对这些代理生效")
	accessWhitelist    = flag.String("access-whitelist", "", "允许访问服务的客户端 IP 或 CIDR，多个值用逗号分隔")
	accessBlacklist    = flag.String("access-blacklist", "", "禁止访问服务的客户端 IP 或 CIDR，多个值用逗号分隔")
	maxBodySize        = flag.Int64("max-body-size", 10<<20, "Webhook 请求体大小上限（字节）；0 表示不限制")

	pidFile *pidfile.PIDFile
	setUID  = 0
	setGID  = 0
	socket  = ""
	addr    = ""
)

// Main runs the command once using process arguments and exits on fatal errors.
// Build metadata is supplied by the executable entrypoint for -ldflags compatibility.
func Main(buildVersion, manifestPublicKey string) {
	version = buildVersion
	updateManifestPublicKey = manifestPublicKey
	if len(os.Args) > 1 && os.Args[1] == "service" {
		os.Exit(runServiceCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(runConfigCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "hooks" {
		os.Exit(runHooksCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		os.Exit(runAgentCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if isUpdateCommand(os.Args) {
		os.Exit(runUpdateCommand(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}

	registerLocalHookFlags()

	// register platform-specific flags
	platformFlags()
	flag.Usage = writeMainHelp
	flag.CommandLine.Usage = writeMainHelp

	// Extract -config / -c from os.Args before flag.Parse() sees it.
	configFile = extractConfigFlag()
	if configFile != "" {
		if err := loadConfigFile(configFile); err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
	}

	flag.Parse()
	if *displayBuildInfo {
		if *justDisplayVersion || *justListCiphers {
			fmt.Fprintln(os.Stderr, "build-info 不能与 version 或 list-cipher-suites 同时使用")
			os.Exit(2)
		}
		if err := json.NewEncoder(os.Stdout).Encode(buildinfo.Current(version)); err != nil {
			fmt.Fprintln(os.Stderr, "输出构建身份失败:", err)
			os.Exit(1)
		}
		return
	}

	if err := initTrustedProxies(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if err := initAccessControl(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if *maxBodySize < 0 {
		fmt.Println("error: max-body-size must be zero or greater")
		os.Exit(1)
	}

	if err := initExecutionSettings(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}

	if *justDisplayVersion {
		fmt.Println("webhook version " + version)
		os.Exit(0)
	}

	if *justListCiphers {
		err := writeTLSSupportedCipherStrings(os.Stdout, getTLSMinVersion(*tlsMinVersion))
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	role, err := loadServiceRole()
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if serve := role.standalone(); serve != nil {
		log.SetPrefix("[webhook] ")
		if *logPath != "" {
			file, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				log.Fatal(err)
			}
			defer file.Close()
			log.SetOutput(file)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := serve(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := role.prepare(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}

	if (setUID != 0 || setGID != 0) && (setUID == 0 || setGID == 0) {
		fmt.Println("error: setuid and setgid options must be used together")
		os.Exit(1)
	}

	if *debug || *logPath != "" {
		*verbose = true
	}

	if len(hooksFiles) == 0 && len(hooksDirectories) == 0 && role.usesLocalHooks() {
		hooksFiles = append(hooksFiles, "hooks.json")
	}

	if err := initAdmin(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if err := initStatus(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}

	// logQueue is a queue for log messages encountered during startup. We need
	// to queue the messages so that we can handle any privilege dropping and
	// log file opening prior to writing our first log message.
	var logQueue []string

	// by default the listen address is ip:port (default 0.0.0.0:9000), but
	// this may be modified by trySocketListener
	addr = fmt.Sprintf("%s:%d", *ip, *port)

	var ln net.Listener
	if !role.onlyViaHub() {
		var err error
		ln, err = trySocketListener()
		if err != nil {
			logQueue = append(logQueue, fmt.Sprintf("error listening on socket: %s", err))
		} else if ln == nil {
			// Open listener early so we can drop privileges.
			ln, err = net.Listen("tcp", addr)
			if err != nil {
				logQueue = append(logQueue, fmt.Sprintf("error listening on port: %s", err))
			}
		}
	}

	if setUID != 0 {
		err := dropPrivileges(setUID, setGID)
		if err != nil {
			logQueue = append(logQueue, fmt.Sprintf("error dropping privileges: %s", err))
			// we'll bail out below
		}
	}

	if *logPath != "" {
		file, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			logQueue = append(logQueue, fmt.Sprintf("error opening log file %q: %v", *logPath, err))
			// we'll bail out below
		} else {
			if err := file.Chmod(0o600); err != nil {
				logQueue = append(logQueue, fmt.Sprintf("error securing log file %q: %v", *logPath, err))
				_ = file.Close()
			} else {
				log.SetOutput(file)
			}
		}
	}

	log.SetPrefix("[webhook] ")
	log.SetFlags(log.Ldate | log.Ltime)

	if len(logQueue) != 0 {
		for i := range logQueue {
			log.Println(logQueue[i])
		}

		os.Exit(1)
	}

	if !*verbose {
		log.SetOutput(ioutil.Discard)
	}

	// Create pidfile
	if *pidPath != "" {
		var err error

		pidFile, err = pidfile.New(*pidPath)
		if err != nil {
			log.Fatalf("Error creating pidfile: %v", err)
		}

		defer func() {
			// NOTE(moorereason): my testing shows that this doesn't work with
			// ^C, so we also do a Remove in the signal handler elsewhere.
			if nerr := pidFile.Remove(); nerr != nil {
				log.Print(nerr)
			}
		}()
	}

	log.Println("version " + version + " starting")

	// set os signal watcher
	stopContext, stopSignals := setupSignals()
	defer stopSignals()

	if err := initializeHookSources(); err != nil {
		log.Printf("error initializing hooks sources: %v", err)
		// The listener and PID file are acquired before hooks are loaded (after
		// dropping privileges). os.Exit skips defers, so release them explicitly.
		if ln != nil {
			_ = ln.Close()
		}
		if pidFile != nil {
			_ = pidFile.Remove()
		}
		os.Exit(1)
	}

	stopControl, err := startRuntimeControl()
	if err != nil {
		fmt.Fprintln(os.Stderr, "runtime control:", err)
		os.Exit(1)
	}
	defer stopControl()

	if !*verbose && !*noPanic && len(hooksDirectories) == 0 && lenLoadedHooks() == 0 && role.usesLocalHooks() {
		log.SetOutput(os.Stdout)
		log.Fatalln("couldn't load any hooks from file!\naborting webhook execution since the -verbose flag is set to false.\nIf, for some reason, you want webhook to start without the hooks, either use -verbose flag, or -nopanic")
	}

	if *hotReload || len(hooksDirectories) != 0 {
		if err := startHookWatcher(); err != nil {
			log.Fatal("error creating hooks watcher: ", err)
		}
		defer watcher.Close()
		go watchForFileChange()
	}

	// Clean up input
	*httpMethods = strings.ToUpper(strings.ReplaceAll(*httpMethods, " ", ""))

	handler, err := role.handler()
	if err != nil {
		log.Fatal(err)
	}
	defer role.close()

	// Create common HTTP server settings
	svr := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	if role.runAgent(stopContext, svr) {
		return
	}

	// Serve HTTP
	if !*secure {
		log.Printf("serving hooks on http://%s%s", addr, makeHumanPattern(hooksURLPrefix))
		if *adminEnabled {
			log.Printf("serving admin on http://%s%s", addr, currentAdminAuth.basePath)
		}
		runServiceUntilStopped(stopContext, svr, func() error { return svr.Serve(ln) })

		return
	}

	// Server HTTPS
	svr.TLSConfig = &tls.Config{
		CipherSuites:             getTLSCipherSuites(*tlsCipherSuites),
		CurvePreferences:         []tls.CurveID{tls.CurveP521, tls.CurveP384, tls.CurveP256},
		MinVersion:               getTLSMinVersion(*tlsMinVersion),
		PreferServerCipherSuites: true,
	}
	svr.TLSNextProto = make(map[string]func(*http.Server, *tls.Conn, http.Handler)) // disable http/2

	log.Printf("serving hooks on https://%s%s", addr, makeHumanPattern(hooksURLPrefix))
	if *adminEnabled {
		log.Printf("serving admin on https://%s%s", addr, currentAdminAuth.basePath)
	}
	runServiceUntilStopped(stopContext, svr, func() error { return svr.ServeTLS(ln, *cert, *key) })
}

// makeHumanPattern builds a human-friendly URL for display.
func makeHumanPattern(prefix *string) string {
	return makeBaseURL(prefix) + "/{id}"
}

// makeBaseURL creates the base URL before any mux pattern matching.
func makeBaseURL(prefix *string) string {
	if prefix == nil || *prefix == "" {
		return ""
	}

	return "/" + *prefix
}

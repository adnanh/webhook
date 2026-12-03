package app

import (
	"flag"
	"io"
	"runtime"
)

// Describe deployment configuration independently of flags compiled into the
// running updater. A trimmed build must still inspect another build's config.
// Values are detached and errors never print potentially sensitive input.
func newServiceConfigSchema() *flag.FlagSet {
	fs := flag.NewFlagSet("service-config", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, name := range []string{
		"ip", "logfile", "status-path", "cert", "key", "tls-min-version", "cipher-suites",
		"pidfile", "real-ip-header", "trusted-proxies", "access-whitelist", "access-blacklist",
		"admin-path", "admin-totp-secret", "admin-jwt-secret", "admin-session-ttl",
		"network-config", "update-repository", "update-state-dir", "runtime-dir", "socket",
		"command-timeout", "command-user", "command-group", "urlprefix", "http-methods", "hooks", "hooks-dir", "header",
	} {
		fs.String(name, "", "")
	}
	for _, name := range []string{
		"verbose", "debug", "secure", "version", "build-info", "list-cipher-suites", "x-request-id",
		"admin", "admin-cookie-secure", "update-enabled", "nopanic", "hotreload", "template", "strict-hook-validation",
	} {
		fs.Bool(name, false, "")
	}
	for _, name := range []string{"port", "x-request-id-limit", "admin-login-limit", "max-concurrency", "max-total-concurrency", "command-output-limit"} {
		fs.Int(name, 0, "")
	}
	for _, name := range []string{"max-body-size", "max-multipart-mem"} {
		fs.Int64(name, 0, "")
	}
	fs.Duration("shutdown-timeout", 0, "")
	fs.Bool("command-inherit-environment", true, "")
	fs.Duration("read-body-timeout", 0, "")
	if runtime.GOOS != "windows" {
		fs.Int("setuid", 0, "")
		fs.Int("setgid", 0, "")
	}
	return fs
}

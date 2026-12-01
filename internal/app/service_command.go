package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/xtulnx/webhook/internal/buildinfo"
	"io"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ghodss/yaml"
)

const managedServiceName = "webhook.service"
const managedUnitPath = "/etc/systemd/system/webhook.service"
const serviceMarker = "# webhook-managed-v1 "

type serviceInstallSpec struct {
	Executable       string `json:"executable"`
	Config           string `json:"config"`
	Directory        string `json:"workingDirectory"`
	User             string `json:"user"`
	RuntimeDirectory string `json:"runtimeDirectory"`
	ShutdownTimeout  string `json:"shutdownTimeout,omitempty"`
	UID              int    `json:"-"`
	GID              int    `json:"-"`
}

type serviceOptions struct {
	Action  string
	Spec    serviceInstallSpec
	DryRun  bool
	Timeout time.Duration
}

func runServiceCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, "用法：webhook service <install|uninstall|start|stop|restart|status|enable|disable> [参数]\n原生管理本工具注册的系统服务。")
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	action := args[0]
	switch action {
	case "install", "uninstall", "start", "stop", "restart", "status", "enable", "disable":
	default:
		fmt.Fprintln(stderr, "未知 service 子命令")
		return 2
	}
	fs := flag.NewFlagSet("webhook service "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	setCommandHelp(fs, "原生操作固定的 webhook 系统服务；不调用辅助脚本，不自动提权。")
	opts := serviceOptions{Action: action}
	_ = fs.Bool("json", false, "输出 JSON")
	fs.DurationVar(&opts.Timeout, "timeout", 15*time.Second, "等待系统服务操作的超时")
	if action == "install" {
		fs.StringVar(&opts.Spec.Config, "config", "", "总配置文件（必填）")
		fs.StringVar(&opts.Spec.Directory, "working-directory", "", "工作目录（必填）")
		fs.StringVar(&opts.Spec.User, "user", "", "已存在的运行用户（必填）")
		fs.BoolVar(&opts.DryRun, "dry-run", false, "预览单元与安装路径，不创建文件或连接系统服务管理器")
	}
	if e := fs.Parse(args[1:]); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || opts.Timeout <= 0 {
		fmt.Fprintln(stderr, "无效参数或超时")
		return 2
	}
	if runtime.GOOS != "linux" {
		fmt.Fprintln(stderr, "当前平台的原生服务管理尚未实现；本阶段仅支持 Linux systemd")
		return 1
	}
	if action == "install" {
		if opts.Spec.Config == "" || opts.Spec.Directory == "" || opts.Spec.User == "" {
			fmt.Fprintln(stderr, "install 需要 config、working-directory 和 user")
			return 2
		}
		spec, e := prepareServiceInstall(opts.Spec)
		if e != nil {
			fmt.Fprintln(stderr, e)
			return 1
		}
		opts.Spec = spec
	}
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()
	result, e := servicePlatformOperation(ctx, opts)
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	return writeManagementJSON(stdout, stderr, result)
}

func prepareServiceInstall(s serviceInstallSpec) (serviceInstallSpec, error) {
	var e error
	s.Config, e = canonicalRuntimePath(s.Config)
	if e != nil {
		return s, e
	}
	s.Directory, e = canonicalRuntimePath(s.Directory)
	if e != nil {
		return s, e
	}
	info, e := os.Stat(s.Config)
	if e != nil || !info.Mode().IsRegular() {
		return s, errors.New("总配置必须是普通文件")
	}
	info, e = os.Stat(s.Directory)
	if e != nil || !info.IsDir() {
		return s, errors.New("工作目录必须是目录")
	}
	exe, e := os.Executable()
	if e != nil {
		return s, e
	}
	s.Executable, e = canonicalRuntimePath(exe)
	if e != nil {
		return s, e
	}
	if strings.ContainsAny(s.User, "\x00\r\n\t /\\%$") || s.User == "" {
		return s, errors.New("服务用户名称无效")
	}
	u, e := user.Lookup(s.User)
	if e != nil {
		return s, errors.New("服务用户不存在")
	}
	s.UID, e = strconv.Atoi(u.Uid)
	if e != nil {
		return s, e
	}
	s.GID, e = strconv.Atoi(u.Gid)
	if e != nil {
		return s, e
	}
	raw, e := os.ReadFile(s.Config)
	if e != nil {
		return s, e
	}
	var cfg map[string]interface{}
	if e = yaml.Unmarshal(raw, &cfg); e != nil {
		return s, errors.New("总配置解析失败")
	}
	s.ShutdownTimeout = defaultShutdownTimeout.String()
	if value, ok := cfg["shutdown-timeout"]; ok {
		s.ShutdownTimeout = fmt.Sprint(value)
	}
	grace, e := time.ParseDuration(s.ShutdownTimeout)
	if e != nil || grace < 0 {
		return s, errors.New("shutdown-timeout 必须为非负时长")
	}
	s.ShutdownTimeout = grace.String()
	s.RuntimeDirectory = "/run/webhook"
	if v, ok := cfg["runtime-dir"]; ok {
		value, ok := v.(string)
		if !ok {
			return s, errors.New("runtime-dir 必须是路径")
		}
		if value != "" {
			if !filepath.IsAbs(value) {
				value = filepath.Join(s.Directory, value)
			}
			s.RuntimeDirectory = filepath.Clean(value)
		}
	}
	if s.RuntimeDirectory != "/run/webhook" && (s.RuntimeDirectory == "/run" || strings.HasPrefix(s.RuntimeDirectory, "/run/")) {
		return s, errors.New("首版仅支持 /run/webhook 或持久目录中的自定义 runtime-dir")
	}
	if !supportsLocalHooks {
		if err := validateBuildConfigFields(cfg); err != nil {
			return s, err
		}
		if err := validateUpdateMigration(s.Config, s.Directory, "hub"); err != nil {
			return s, err
		}
	}
	if buildinfo.BinaryType == buildinfo.TypeAgent {
		if err := validateUpdateMigration(s.Config, s.Directory, "agent"); err != nil {
			return s, err
		}
	}
	// A readable and structurally valid configuration is an installation prerequisite.
	if _, e = readLocalHooks(localHookOptions{Config: s.Config, Directory: s.Directory}); e != nil {
		return s, e
	}
	if _, e = renderManagedUnit(s); e != nil {
		return s, e
	}
	return s, nil
}

// ExecStart arguments use systemd quoting and both specifier and environment expansion.
func systemdArgument(value string) (string, error) {
	if strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("systemd 参数不能包含 NUL 或换行")
	}
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "$", "$$")
	return strconv.Quote(value), nil
}

func renderManagedUnit(s serviceInstallSpec) ([]byte, error) {
	return renderServiceUnitWithPolicy(s, false, true)
}

func renderServiceUnit(s serviceInstallSpec, legacy bool) ([]byte, error) {
	return renderServiceUnitWithPolicy(s, legacy, false)
}

func renderServiceUnitWithPolicy(s serviceInstallSpec, legacy, shutdownPolicy bool) ([]byte, error) {
	for _, p := range []string{s.Config, s.Directory, s.Executable, s.RuntimeDirectory} {
		if !path.IsAbs(p) {
			return nil, errors.New("服务路径必须是绝对路径")
		}
	}
	wd := strings.ReplaceAll(s.Directory, "%", "%%")
	user := strings.ReplaceAll(s.User, "%", "%%")
	if strings.ContainsAny(wd+user, "\x00\r\n") {
		return nil, errors.New("systemd 参数不能包含 NUL 或换行")
	}
	// WorkingDirectory and User are literal settings. Only ExecStart uses word quoting.
	if legacy {
		wd = strconv.Quote(wd)
		user = strconv.Quote(user)
	} else if strings.TrimSpace(wd) != wd || strings.HasSuffix(wd, "\\") ||
		strings.TrimSpace(user) != user || strings.HasSuffix(user, "\\") {
		return nil, errors.New("systemd 工作目录和用户不能以空白或反斜杠结尾")
	}
	parts := []string{}
	args := []string{s.Executable, "-config", s.Config}
	if supportsLocalHooks {
		args = append(args, "-runtime-dir", s.RuntimeDirectory)
	}
	var stopSeconds int64
	if shutdownPolicy {
		value := s.ShutdownTimeout
		if value == "" {
			value = defaultShutdownTimeout.String()
		}
		grace, err := time.ParseDuration(value)
		if err != nil || grace < 0 {
			return nil, errors.New("shutdown-timeout 必须为非负时长")
		}
		// Snapshot the grace period in ExecStart so later YAML edits cannot
		// silently exceed systemd's installed stop budget. Add two seconds for
		// cleanup and three seconds for scheduling/manager overhead.
		stopSeconds = int64(grace/time.Second) + int64(shutdownCleanupTimeout/time.Second) + 3
		if grace%time.Second != 0 {
			stopSeconds++
		}
		args = append(args, "-shutdown-timeout", grace.String())
	}
	for _, arg := range args {
		v, e := systemdArgument(arg)
		if e != nil {
			return nil, e
		}
		parts = append(parts, v)
	}
	metadata, e := json.Marshal(s)
	if e != nil {
		return nil, e
	}
	body := serviceMarker + base64.StdEncoding.EncodeToString(metadata) + "\n[Unit]\nDescription=Webhook service\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=simple\nUser=" + user + "\nWorkingDirectory=" + wd + "\nExecStart=" + strings.Join(parts, " ") + "\nRestart=on-failure\nRestartSec=5\nNoNewPrivileges=true\n"
	if shutdownPolicy {
		body += fmt.Sprintf("KillMode=mixed\nTimeoutStopSec=%ds\n", stopSeconds)
	}
	if s.RuntimeDirectory == "/run/webhook" {
		body += "RuntimeDirectory=webhook\nRuntimeDirectoryMode=0700\n"
	}
	body += "\n[Install]\nWantedBy=multi-user.target\n"
	return []byte(body), nil
}
func parseManagedUnit(raw []byte) (serviceInstallSpec, error) {
	var s serviceInstallSpec
	line, _, _ := strings.Cut(string(raw), "\n")
	if !strings.HasPrefix(line, serviceMarker) {
		return s, errors.New("拒绝接管非本工具创建的服务")
	}
	data, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, serviceMarker))
	if e != nil {
		return s, errors.New("服务管理记录损坏")
	}
	if e = json.Unmarshal(data, &s); e != nil {
		return s, e
	}
	expected, e := renderManagedUnit(s)
	if e == nil && string(raw) == string(expected) {
		return s, nil
	}
	// Only historical metadata without a shutdown snapshot can describe old
	// units. Recognize exact quoted and unquoted versions for safe migration.
	if s.ShutdownTimeout == "" {
		for _, quoted := range []bool{false, true} {
			legacy, err := renderServiceUnit(s, quoted)
			if err == nil && string(raw) == string(legacy) {
				return s, nil
			}
		}
	}
	return s, errors.New("服务单元已被修改，拒绝覆盖或操作")
}

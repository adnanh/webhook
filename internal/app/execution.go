//go:build !hub

package app

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
)

var (
	commandInheritEnvironment = flag.Bool("command-inherit-environment", true, "Hook 命令是否继承服务环境；false 时只传入运行用户信息及显式映射的变量")
	commandUser               = flag.String("command-user", "", "Hook 命令的默认运行用户名或 UID（Unix）；空值继承服务身份")
	commandGroup              = flag.String("command-group", "", "Hook 命令的默认运行组名或 GID（Unix）；空值使用目标用户主组或服务组")
	commandTimeout            = flag.String("command-timeout", "", "Hook 命令的默认执行超时（例如 30s）；0 表示不限制")
	maxConcurrency            = flag.Int("max-concurrency", 0, "每个 Hook 的默认最大并发执行数；0 表示不限制")
	maxTotalConcurrency       = flag.Int("max-total-concurrency", 0, "服务所有 Hook 的总执行并发上限；0 表示不限制")
	totalExecutionSlots       chan struct{}
	commandOutputLimit        = flag.Int("command-output-limit", 1<<20, "每次命令最多保留的 stdout/stderr 合并字节数；0 表示不限制")
	defaultExecTimeout        time.Duration

	errHookConcurrencyLimit  = errors.New("hook concurrency limit reached")
	errTotalConcurrencyLimit = errors.New("service concurrency limit reached")
)

type hookExecutionLimiter struct {
	limit  int
	tokens chan struct{}
}

var hookExecutionLimiters = struct {
	mu     sync.Mutex
	byHook map[string]*hookExecutionLimiter
}{
	byHook: make(map[string]*hookExecutionLimiter),
}

func initExecutionSettings() error {
	if _, err := resolveCommandIdentity(*commandUser, *commandGroup); err != nil {
		return err
	}
	value := strings.TrimSpace(*commandTimeout)
	switch value {
	case "", "0":
		defaultExecTimeout = 0
	default:
		timeout, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("invalid command-timeout: %w", err)
		}
		if timeout < 0 {
			return errors.New("command-timeout must be zero or greater")
		}
		defaultExecTimeout = timeout
	}

	if *maxConcurrency < 0 {
		return errors.New("max-concurrency must be zero or greater")
	}
	if *commandOutputLimit < 0 {
		return errors.New("command-output-limit must be zero or greater")
	}
	if *maxTotalConcurrency < 0 {
		return errors.New("max-total-concurrency must be zero or greater")
	}
	if *shutdownTimeout < 0 {
		return errors.New("shutdown-timeout must be zero or greater")
	}
	totalExecutionSlots = nil
	if *maxTotalConcurrency > 0 {
		totalExecutionSlots = make(chan struct{}, *maxTotalConcurrency)
	}

	return nil
}

// commandOutput keeps draining both streams after the capture limit is reached,
// so a verbose child cannot block on a full pipe or grow the capture indefinitely.
// os/exec serializes writes when Stdout and Stderr share this writer.
type commandOutput struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *commandOutput) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit > 0 && len(p) > b.limit-b.buffer.Len() {
		p = p[:b.limit-b.buffer.Len()]
		b.truncated = true
	}
	_, err := b.buffer.Write(p)
	return n, err
}

func (b *commandOutput) String() string { return b.buffer.String() }

func handleHook(h *hook.Hook, r *hook.Request) (string, error) {
	release, err := acquireHookExecutionSlot(h)
	if err != nil {
		return "", err
	}

	return executeHook(h, r, true, release)
}

func handleHookAsync(h *hook.Hook, r *hook.Request) error {
	release, err := acquireHookExecutionSlot(h)
	if err != nil {
		return err
	}

	// Transfer ownership of multipart temporary files before net/http cleans the
	// original request when the asynchronous response returns.
	if r.RawRequest != nil && r.RawRequest.MultipartForm != nil {
		cloned := *r
		raw := *r.RawRequest
		cloned.RawRequest = &raw
		r.RawRequest.MultipartForm = nil
		r = &cloned
	}
	go func() {
		_, _ = executeHook(h, r, false, release)
	}()

	return nil
}

func hookExecutionErrorStatus(err error) (int, string) {
	if errors.Is(err, errServiceStopping) {
		return http.StatusServiceUnavailable, "Service is stopping."
	}
	if errors.Is(err, errTotalConcurrencyLimit) {
		return http.StatusServiceUnavailable, "Service concurrency limit exceeded. Please try again later."
	}
	if errors.Is(err, errHookConcurrencyLimit) {
		return http.StatusServiceUnavailable, "Hook concurrency limit exceeded. Please try again later."
	}

	return http.StatusInternalServerError, "Error occurred while executing the hook's command. Please check your logs for more details."
}

func acquireHookExecutionSlot(h *hook.Hook) (func(), error) {
	releaseExecution, err := serviceExecutions.begin()
	if err != nil {
		return nil, err
	}
	releaseSlot, err := acquireHookCapacity(h)
	if err != nil {
		releaseExecution()
		return nil, err
	}
	return func() { releaseSlot(); releaseExecution() }, nil
}

func acquireHookCapacity(h *hook.Hook) (func(), error) {
	limit, err := h.EffectiveMaxConcurrency(*maxConcurrency)
	if err != nil {
		return nil, err
	}
	releaseTotal := func() {}
	if slots := totalExecutionSlots; slots != nil {
		select {
		case slots <- struct{}{}:
			releaseTotal = func() { <-slots }
		default:
			return nil, errTotalConcurrencyLimit
		}
	}
	if limit == 0 {
		return releaseTotal, nil
	}

	limiter := executionLimiterForHook(h.ID, limit)

	select {
	case limiter.tokens <- struct{}{}:
		return func() {
			<-limiter.tokens
			releaseTotal()
		}, nil
	default:
		releaseTotal()
		return nil, fmt.Errorf("%w (%d running)", errHookConcurrencyLimit, limit)
	}
}

func executionLimiterForHook(id string, limit int) *hookExecutionLimiter {
	hookExecutionLimiters.mu.Lock()
	defer hookExecutionLimiters.mu.Unlock()

	limiter := hookExecutionLimiters.byHook[id]
	if limiter == nil || limiter.limit != limit {
		limiter = &hookExecutionLimiter{
			limit:  limit,
			tokens: make(chan struct{}, limit),
		}
		hookExecutionLimiters.byHook[id] = limiter
	}

	return limiter
}

func hookExecutionContext(h *hook.Hook, r *hook.Request, waitForCommand bool) (context.Context, context.CancelFunc, bool, error) {
	timeout, err := h.EffectiveCommandTimeout(defaultExecTimeout)
	if err != nil {
		return nil, nil, false, err
	}

	ctx := serviceExecutions.ctx
	if waitForCommand && r != nil && r.RawRequest != nil {
		ctx = r.RawRequest.Context()
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(serviceExecutions.ctx, cancel)
	cleanup := func() { stop(); cancel() }
	if timeout > 0 {
		timed, stopTimeout := context.WithTimeout(ctx, timeout)
		return timed, func() { stopTimeout(); cleanup() }, true, nil
	}
	return ctx, cleanup, true, nil
}

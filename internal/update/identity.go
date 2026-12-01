package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/xtulnx/webhook/internal/buildinfo"
)

const maxProbeOutput = 64 << 10

type probeOutput struct {
	data     bytes.Buffer
	overflow bool
}

func (b *probeOutput) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > maxProbeOutput-b.data.Len() {
		p = p[:maxProbeOutput-b.data.Len()]
		b.overflow = true
	}
	_, err := b.data.Write(p)
	return n, err
}

func queryExecutable(ctx context.Context, path, flag string) (string, string, error) {
	cmd := exec.CommandContext(ctx, path, flag)
	cmd.WaitDelay = time.Second
	var out, stderr probeOutput
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if out.overflow || stderr.overflow {
		return "", "", errors.New("executable identity output exceeds limit")
	}
	return out.data.String(), stderr.data.String(), err
}

func inspectExecutable(ctx context.Context, path string) (buildinfo.Info, error) {
	var identity buildinfo.Info
	stat, err := os.Stat(path)
	if err != nil {
		return identity, err
	}
	if !stat.Mode().IsRegular() {
		return identity, fmt.Errorf("%s is not a regular file", path)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, stderr, err := queryExecutable(ctx, path, "-build-info")
	if err == nil {
		if err = json.Unmarshal([]byte(out), &identity); err != nil {
			return identity, errors.New("invalid executable identity JSON")
		}
		if identity.SchemaVersion != 1 || identity.Product != buildinfo.Product {
			return identity, errors.New("unsupported executable identity schema or product")
		}
		if err = validateRepository(identity.Repository); err != nil {
			return identity, errors.New("invalid executable identity repository")
		}
		switch identity.BinaryType {
		case "full", "webhook", "hub", "agent":
		default:
			return identity, errors.New("unknown executable build type")
		}
		if identity.OS != runtime.GOOS || identity.Arch != runtime.GOARCH {
			return identity, errors.New("executable identity does not match this platform")
		}
	} else {
		var exit *exec.ExitError
		firstLine, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
		if out != "" || !errors.As(err, &exit) || exit.ExitCode() != 2 || strings.TrimSpace(firstLine) != "flag provided but not defined: -build-info" {
			return identity, fmt.Errorf("read executable identity: %w", err)
		}
		out, _, err = queryExecutable(ctx, path, "-version")
		if err != nil {
			return identity, fmt.Errorf("read legacy executable version: %w", err)
		}
		version, found := strings.CutPrefix(strings.TrimSpace(out), "webhook version ")
		if !found {
			return identity, errors.New("executable did not report a legacy webhook version")
		}
		identity = buildinfo.Current(version)
		// Historical binaries predate trimmed builds. Their identity must not
		// inherit the type of the updater performing the probe.
		identity.BinaryType = buildinfo.TypeFull
	}
	if strings.ContainsAny(identity.Version, " \t\r\n") {
		return identity, errors.New("invalid executable version")
	}
	if _, ok := parseVersion(identity.Version); !ok {
		return identity, errors.New("invalid executable version")
	}
	return identity, nil
}

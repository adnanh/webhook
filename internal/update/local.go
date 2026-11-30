package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// CheckLocal runs the trusted local candidate and installed binary to read their versions.
func CheckLocal(ctx context.Context, source, target string, options ...TypeChangeOptions) (Result, error) {
	target, err := resolveTarget(target)
	if err != nil {
		return Result{}, err
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return Result{}, err
	}
	return checkLocalVersions(ctx, source, target, options...)
}

func checkLocalVersions(ctx context.Context, source, target string, options ...TypeChangeOptions) (Result, error) {
	current, err := inspectExecutable(ctx, target)
	if err != nil {
		return Result{}, err
	}
	candidate, err := inspectExecutable(ctx, source)
	if err != nil {
		return Result{}, err
	}
	var o TypeChangeOptions
	if len(options) > 0 {
		o = options[0]
	}
	wanted, err := selectedType(current.BinaryType, o)
	if err != nil {
		return Result{}, err
	}
	if candidate.BinaryType != wanted {
		return Result{}, fmt.Errorf("candidate type %s does not match selected type %s", candidate.BinaryType, wanted)
	}
	return Result{CurrentType: current.BinaryType, LatestType: candidate.BinaryType,
		CurrentVersion: current.Version,
		LatestVersion:  candidate.Version,
		Available:      CompareVersions(candidate.Version, current.Version) > 0 || candidate.BinaryType != current.BinaryType,
		CheckedAt:      time.Now().UTC(),
	}, nil
}

// ApplyLocal explicitly installs a trusted local binary, including a same-version
// build or downgrade. The staged copy is probed before it replaces the target.
func ApplyLocal(ctx context.Context, source, target, stateDir string, options ...TypeChangeOptions) (State, error) {
	target, err := resolveTarget(target)
	if err != nil {
		return State{}, err
	}
	unlock, err := acquireUpdateLock(target + ".update.lock")
	if err != nil {
		return State{}, err
	}
	defer unlock()
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return State{}, err
	}
	if !sourceInfo.Mode().IsRegular() {
		return State{}, fmt.Errorf("local update requires a regular source file")
	}
	input, err := os.Open(source)
	if err != nil {
		return State{}, err
	}
	defer input.Close()
	sourceInfo, err = input.Stat()
	if err != nil {
		return State{}, err
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return State{}, err
	}
	if !sourceInfo.Mode().IsRegular() || !targetInfo.Mode().IsRegular() {
		return State{}, fmt.Errorf("local update requires regular executable files")
	}
	if os.SameFile(sourceInfo, targetInfo) {
		return State{}, fmt.Errorf("local update source and target are the same file")
	}

	pattern := ".webhook-local-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	staged, err := os.CreateTemp(filepath.Dir(target), pattern)
	if err != nil {
		return State{}, err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(staged, hash), io.LimitReader(input, maxBinarySize+1))
	if err != nil {
		return State{}, err
	}
	if size > maxBinarySize {
		return State{}, fmt.Errorf("local binary exceeds %d bytes", maxBinarySize)
	}
	if err := staged.Chmod(targetInfo.Mode().Perm()); err != nil {
		return State{}, err
	}
	if err := staged.Sync(); err != nil {
		return State{}, err
	}
	if err := staged.Close(); err != nil {
		return State{}, err
	}
	result, err := checkLocalVersions(ctx, staged.Name(), target, options...)
	if err != nil {
		return State{}, err
	}
	var o TypeChangeOptions
	if len(options) > 0 {
		o = options[0]
	}
	if err := checkTypeMigration(staged.Name(), result.CurrentType, result.LatestType, o); err != nil {
		return State{}, err
	}
	stateDir, err = prepareStateDir(stateDir)
	if err != nil {
		return State{}, err
	}
	unlockState, err := acquireStateLock(stateDir)
	if err != nil {
		return State{}, err
	}
	defer unlockState()
	return installBinary(staged.Name(), target, stateDir, result.CurrentVersion, result.LatestVersion, hex.EncodeToString(hash.Sum(nil)), result.CurrentType, result.LatestType)
}

func localVersion(ctx context.Context, path string) (string, error) {
	identity, err := inspectExecutable(ctx, path)
	return identity.Version, err
}

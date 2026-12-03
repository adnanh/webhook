//go:build !hub

package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xtulnx/webhook/internal/hook"
)

type hookDiskSnapshot struct {
	path  string
	info  os.FileInfo
	data  []byte
	hooks hook.Hooks
}

func readHookSnapshot(path string) (hookDiskSnapshot, error) {
	var s hookDiskSnapshot
	s.path = path
	info, err := os.Lstat(path)
	if err != nil {
		return s, err
	}
	if !info.Mode().IsRegular() {
		return s, fmt.Errorf("Hook write source must be a regular file, not a symlink: %s", path)
	}
	s.info = info
	s.data, err = os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err = s.hooks.LoadFromBytesStrict(s.data); err != nil {
		return s, fmt.Errorf("invalid or unknown Hook fields in %s", path)
	}
	return s, nil
}
func (s hookDiskSnapshot) unchanged() error {
	info, err := os.Lstat(s.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(s.info, info) {
		return errors.New("Hook source replaced concurrently")
	}
	current, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, s.data) {
		return errors.New("Hook source edited concurrently")
	}
	return nil
}

func writeHookReplacement(path string, data []byte, original os.FileInfo, checks ...func() error) error {
	if original != nil && len(checks) == 0 {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snapshot := hookDiskSnapshot{path: path, info: original, data: raw}
		checks = append(checks, snapshot.unchanged)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".webhook-write-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()
	if original != nil {
		if err = preserveHookFileMetadata(tmp, original, path); err != nil {
			return err
		}
	} else if err = tmp.Chmod(0600); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	check := func() error {
		for _, validate := range checks {
			if err := validate(); err != nil {
				return err
			}
		}
		return nil
	}
	return replaceHookFileChecked(name, path, original != nil, check)
}

// commitHookSnapshot is called only while all participating directory locks are held.
// External editors do not cooperate; the final comparison detects known changes
// but does not claim filesystem compare-and-swap semantics.
func commitHookSnapshot(all []hookDiskSnapshot, target string, next hook.Hooks) (string, error) {
	data, err := marshalHooksFile(target, next)
	if err != nil {
		return "", err
	}
	return commitFileSnapshot(all, target, data)
}

// Configuration editing shares the same backup, metadata and replacement rules.
func commitFileSnapshot(all []hookDiskSnapshot, target string, data []byte) (string, error) {
	var source *hookDiskSnapshot
	for i := range all {
		if all[i].path == target {
			source = &all[i]
		}
		if err := all[i].unchanged(); err != nil {
			return "", err
		}
	}
	if source == nil {
		return "", errUnknownHookFile
	}
	backup, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".backup-*")
	if err != nil {
		return "", err
	}
	name := backup.Name()
	ok := false
	defer func() {
		backup.Close()
		if !ok {
			os.Remove(name)
		}
	}()
	if err = preserveHookFileMetadata(backup, source.info, target); err != nil {
		return "", err
	}
	if _, err = backup.Write(source.data); err != nil {
		return "", err
	}
	if err = backup.Sync(); err != nil {
		return "", err
	}
	if err = backup.Close(); err != nil {
		return "", err
	}
	for _, s := range all {
		if err = s.unchanged(); err != nil {
			return "", err
		}
	}
	check := func() error {
		for _, s := range all {
			if err := s.unchanged(); err != nil {
				return err
			}
		}
		return nil
	}
	if err = writeHookReplacement(target, data, source.info, check); err != nil {
		return "", err
	}
	ok = true
	return name, nil
}

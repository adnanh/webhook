//go:build windows

package app

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

func lockHookDirectory(dir string) (func(), error) {
	f, err := openHookLock(dir)
	if err != nil {
		return nil, err
	}
	overlap := &windows.Overlapped{}
	if err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlap); err != nil {
		f.Close()
		return nil, fmt.Errorf("Hook configuration is locked by another writer: %w", err)
	}
	return func() { _ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, overlap); f.Close() }, nil
}

func prepareHookLockFile(_ *os.File, _ string) error { return nil }

package update

import (
	"fmt"
	"os"
	"path/filepath"
)

// Lock files are shared by local/online updates and rollback, independently of
// the caller's executable. A crash leaves a lock that requires manual removal.
func acquireUpdateLock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("acquire update lock %s (another update may be running): %w", path, err)
	}
	if _, err := fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, err
	}
	return func() { _ = os.Remove(path) }, nil
}

func acquireStateLock(stateDir string) (func(), error) {
	return acquireUpdateLock(filepath.Join(stateDir, ".webhook-update.lock"))
}

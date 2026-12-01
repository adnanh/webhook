//go:build !windows && !hub

package app

import (
	"fmt"
	"os"
	"syscall"
)

func preserveHookFileMetadata(f *os.File, original os.FileInfo, _ string) error {
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot preserve Hook ownership")
	}
	if err := f.Chown(int(stat.Uid), int(stat.Gid)); err != nil {
		return err
	}
	return f.Chmod(original.Mode().Perm())
}
func replaceHookFile(from, to string, _ bool) error { return os.Rename(from, to) }

func replaceHookFileChecked(from, to string, exists bool, check func() error) error {
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return replaceHookFile(from, to, exists)
}

// A privileged CLI must not leave a root-only lock in a service-owned directory.

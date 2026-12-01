package app

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
)

// Directory locks remain on disk: unlinking an unlocked lock file races with
// another process opening it. All cooperating writers lock in canonical order.
func lockHookDirectories(paths []string) (func(), error) {
	dirs := map[string]bool{}
	for _, p := range paths {
		d, e := filepath.EvalSymlinks(filepath.Dir(p))
		if e != nil {
			return nil, e
		}
		d, e = filepath.Abs(d)
		if e != nil {
			return nil, e
		}
		dirs[d] = true
	}
	ordered := make([]string, 0, len(dirs))
	for d := range dirs {
		ordered = append(ordered, d)
	}
	sort.Strings(ordered)
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	for _, d := range ordered {
		unlock, e := lockHookDirectory(d)
		if e != nil {
			release()
			return nil, e
		}
		releases = append(releases, unlock)
	}
	return release, nil
}

func openHookLock(dir string) (*os.File, error) {
	path := filepath.Join(dir, ".webhook-hooks.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err = prepareHookLockFile(f, dir); err != nil {
			f.Close()
			return nil, err
		}
		return f, nil
	}
	if !os.IsExist(err) {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Hook lock is not a regular file")
	}
	f, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, errors.New("Hook lock changed while opening")
	}
	return f, nil
}

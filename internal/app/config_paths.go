package app

import "path/filepath"

func canonicalRuntimePath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	p, e := filepath.Abs(p)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(p)
}

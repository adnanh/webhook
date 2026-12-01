package app

import "github.com/xtulnx/webhook/internal/buildinfo"

func testBuildArgs(args ...string) []string {
	if buildinfo.BinaryType != buildinfo.TypeFull {
		return append([]string{"-tags", buildinfo.BinaryType}, args...)
	}
	return args
}

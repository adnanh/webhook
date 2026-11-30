//go:build windows

package app

import "os/exec"

// Preserve CommandContext's direct-child cancellation until Job Object based
// process-tree management is implemented and verified on Windows.
func configureCommandCancellation(_ *exec.Cmd) {}

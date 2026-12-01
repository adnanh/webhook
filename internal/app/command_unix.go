//go:build !windows && !hub

package app

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func runHookCommand(cmd *exec.Cmd) error { return cmd.Run() }

// Isolate business commands from the server's process group. Descendants which
// stay in this group are cancelled together; deliberately detached sessions
// require an external supervisor and are outside this boundary.
func configureCommandCancellation(cmd *exec.Cmd) {
	if cmd.Cancel == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

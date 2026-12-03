//go:build !windows && !hub && !agent

package app

import (
	"os"
	"syscall"
)

func configAdminTerminateSignal() os.Signal { return syscall.SIGTERM }

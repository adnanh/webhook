//go:build windows && !hub && !agent

package app

import "os"

func configAdminTerminateSignal() os.Signal { return os.Interrupt }

//go:build windows && !hub

package app

import (
	"os"
	"os/exec"

	"github.com/xtulnx/webhook/internal/hook"
)

type commandIdentity struct{}

func resolveCommandIdentity(username, group string) (*commandIdentity, error) {
	return nil, hook.ValidateCommandIdentity(username, group)
}

func (*commandIdentity) configure(*exec.Cmd)           {}
func (*commandIdentity) environment() []string         { return nil }
func (*commandIdentity) prepareFile(*os.File) error    { return nil }
func (*commandIdentity) prepareDirectory(string) error { return nil }

//go:build !windows && !hub

package app

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"github.com/xtulnx/webhook/internal/hook"
)

type commandIdentity struct {
	uid, gid int
	account  *user.User
	groups   []uint32
}

func parseAccountID(value string) (uint32, error) {
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil || n == 1<<32-1 {
		return 0, fmt.Errorf("invalid account ID")
	}
	return uint32(n), nil
}

func resolveCommandIdentity(username, group string) (*commandIdentity, error) {
	if err := hook.ValidateCommandIdentity(username, group); err != nil {
		return nil, err
	}
	if username == "" && group == "" {
		return nil, nil
	}
	identity := &commandIdentity{uid: os.Geteuid(), gid: os.Getegid()}
	if username != "" {
		var account *user.User
		var err error
		if strings.Trim(username, "0123456789") == "" {
			id, _ := strconv.ParseUint(username, 10, 32)
			account, err = user.LookupId(strconv.FormatUint(id, 10))
		} else {
			account, err = user.Lookup(username)
		}
		if err != nil {
			return nil, fmt.Errorf("command-user account lookup failed: %w", err)
		}
		uid, err := parseAccountID(account.Uid)
		if err != nil {
			return nil, fmt.Errorf("command-user UID: %w", err)
		}
		gid, err := parseAccountID(account.Gid)
		if err != nil {
			return nil, fmt.Errorf("command-user primary GID: %w", err)
		}
		identity.uid, identity.gid, identity.account = int(uid), int(gid), account
	}
	if group != "" {
		var gid uint32
		var err error
		if strings.Trim(group, "0123456789") == "" {
			gid, err = parseAccountID(group)
		} else {
			var found *user.Group
			found, err = user.LookupGroup(group)
			if err == nil {
				gid, err = parseAccountID(found.Gid)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("command-group lookup failed: %w", err)
		}
		identity.gid = int(gid)
	}
	// An unprivileged service can explicitly select its current identity without
	// setgroups/setuid. Changing identity requires root; never fall back silently.
	if os.Geteuid() != 0 {
		if identity.uid != os.Geteuid() || identity.gid != os.Getegid() {
			return nil, fmt.Errorf("command-user/command-group requires root to change the command identity")
		}
		return identity, nil
	}
	if identity.account != nil {
		ids, err := identity.account.GroupIds()
		if err != nil {
			return nil, fmt.Errorf("command-user supplementary groups: %w", err)
		}
		for _, value := range ids {
			id, err := parseAccountID(value)
			if err != nil {
				return nil, fmt.Errorf("command-user supplementary group: %w", err)
			}
			identity.groups = append(identity.groups, id)
		}
	} else {
		groups, err := os.Getgroups()
		if err != nil {
			return nil, err
		}
		for _, gid := range groups {
			identity.groups = append(identity.groups, uint32(gid))
		}
	}
	return identity, nil
}

func (identity *commandIdentity) configure(cmd *exec.Cmd) {
	if identity == nil || os.Geteuid() != 0 {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{
		Uid: uint32(identity.uid), Gid: uint32(identity.gid), Groups: identity.groups,
	}
}

func (identity *commandIdentity) environment() []string {
	if identity == nil || identity.account == nil {
		return nil
	}
	return []string{"HOME=" + identity.account.HomeDir, "USER=" + identity.account.Username, "LOGNAME=" + identity.account.Username}
}

// Only newly created input files/directories are passed here. Keep their private
// modes and transfer ownership so the command can read them after dropping UID.
func (identity *commandIdentity) prepareFile(f *os.File) error {
	if identity == nil || os.Geteuid() != 0 {
		return nil
	}
	return f.Chown(identity.uid, identity.gid)
}

func (identity *commandIdentity) prepareDirectory(path string) error {
	if identity == nil || os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(path, identity.uid, identity.gid)
}

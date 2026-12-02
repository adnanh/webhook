package hook

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"unicode"
)

// ValidateCommandIdentity checks configuration without consulting the host's
// account database. Accounts and execution privileges are checked before exec.
func ValidateCommandIdentity(username, group string) error {
	if runtime.GOOS == "windows" && (username != "" || group != "") {
		return fmt.Errorf("command-user and command-group are not supported on Windows")
	}
	for _, field := range []struct{ name, value string }{{"command-user", username}, {"command-group", group}} {
		if field.value == "" {
			continue
		}
		if strings.ContainsAny(field.value, ":/\\") || strings.ContainsFunc(field.value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return fmt.Errorf("%s must be an account name or a non-negative numeric ID", field.name)
		}
		if strings.ContainsAny(field.value[:1], "+-") {
			return fmt.Errorf("%s must be an account name or a non-negative numeric ID", field.name)
		}
		if strings.Trim(field.value, "0123456789") == "" {
			n, err := strconv.ParseUint(field.value, 10, 32)
			if err != nil || n == 1<<32-1 {
				return fmt.Errorf("%s numeric ID is out of range", field.name)
			}
		}
	}
	return nil
}

// EffectiveCommandIdentity inherits each unspecified field independently.
func (h Hook) EffectiveCommandIdentity(defaultUser, defaultGroup string) (string, string) {
	username, group := h.CommandUser, h.CommandGroup
	if username == "" {
		username = defaultUser
	}
	if group == "" {
		group = defaultGroup
	}
	return username, group
}

package update

import (
	"context"
	"errors"
	"fmt"

	"github.com/xtulnx/webhook/internal/buildinfo"
)

type TypeChangeOptions struct {
	BinaryType      string
	ForceTypeChange bool
	// Required on actual type changes; validates the deployment configuration
	// for the selected type before any installed file or backup is replaced.
	ValidateTypeChange func(candidate, binaryType string) error
}

func ValidBinaryType(kind string) bool {
	switch kind {
	case "full", "webhook", "hub", "agent":
		return true
	}
	return false
}
func normalizedType(kind string) string {
	if kind == "" {
		return buildinfo.TypeFull
	}
	return kind
}
func selectedType(current string, o TypeChangeOptions) (string, error) {
	if o.ForceTypeChange && o.BinaryType == "" {
		return "", errors.New("force-type-change requires an explicit type")
	}
	kind := o.BinaryType
	if kind == "" {
		kind = current
	}
	if !ValidBinaryType(kind) {
		return "", fmt.Errorf("unknown build type %q", kind)
	}
	if kind != current && !o.ForceTypeChange {
		return "", errors.New("type change requires --type and --force-type-change")
	}
	return kind, nil
}
func checkTypeMigration(candidate, current, next string, o TypeChangeOptions) error {
	if current == next {
		return nil
	}
	if o.ValidateTypeChange == nil {
		return errors.New("type change requires deployment configuration validation")
	}
	return o.ValidateTypeChange(candidate, next)
}

// ReadIdentity inspects the installed target, defaulting to the current program.
func ReadIdentity(ctx context.Context, target string) (buildinfo.Info, error) {
	path, err := resolveTarget(target)
	if err != nil {
		return buildinfo.Info{}, err
	}
	return inspectExecutable(ctx, path)
}

type downloadStatusError struct {
	code   int
	status string
}

func (e *downloadStatusError) Error() string { return "unexpected HTTP status " + e.status }

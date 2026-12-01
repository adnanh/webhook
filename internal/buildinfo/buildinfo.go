// Package buildinfo defines the identity and default development version of
// xtulnx/webhook. Release builds override main.version through linker flags.
package buildinfo

import "runtime"

const (
	Version     = "1.0.0-dev"
	Repository  = "xtulnx/webhook"
	Product     = "webhook"
	TypeFull    = "full"
	TypeWebhook = "webhook"
	TypeHub     = "hub"
	TypeAgent   = "agent"
)

// Info is the versioned, machine-readable identity of an executable. It contains
// no configuration, credentials, local paths, or environment-dependent settings.
type Info struct {
	SchemaVersion int    `json:"schemaVersion"`
	Product       string `json:"product"`
	Version       string `json:"version"`
	BinaryType    string `json:"binaryType"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Repository    string `json:"repository"`
}

func Current(version string) Info {
	return Info{SchemaVersion: 1, Product: Product, Version: version, BinaryType: BinaryType, OS: runtime.GOOS, Arch: runtime.GOARCH, Repository: Repository}
}

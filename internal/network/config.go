package network

import (
	"net"

	"github.com/xtulnx/webhook/internal/networkconfig"
)

// Aliases keep runtime callers on the same validated configuration types while
// configuration-only consumers can omit this package and all of its transports.
type Config = networkconfig.Config
type HubConfig = networkconfig.HubConfig
type AgentConfig = networkconfig.AgentConfig
type NodePolicy = networkconfig.NodePolicy
type HookRoute = networkconfig.HookRoute
type Service = networkconfig.Service
type Forward = networkconfig.Forward

const (
	DefaultTransportPrefix = networkconfig.DefaultTransportPrefix
	ControlPath            = networkconfig.ControlPath
	DataPath               = networkconfig.DataPath
	SharePath              = networkconfig.SharePath
)

func LoadConfig(path string) (*Config, error) { return networkconfig.LoadConfig(path) }
func ParseConfig(data []byte, base string) (*Config, error) {
	return networkconfig.ParseConfig(data, base)
}
func ValidateAgent(cfg *AgentConfig) error { return networkconfig.ValidateAgent(cfg) }
func ValidShareName(s string) bool         { return networkconfig.ValidShareName(s) }
func ValidHookID(s string) bool            { return networkconfig.ValidHookID(s) }
func PathsOverlap(a, b string) bool        { return networkconfig.PathsOverlap(a, b) }

func validName(s string) bool                             { return networkconfig.ValidName(s) }
func splitDestination(s string) (string, string, bool)    { return networkconfig.SplitDestination(s) }
func parseNetworks(values []string) ([]*net.IPNet, error) { return networkconfig.ParseNetworks(values) }
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

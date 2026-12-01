//go:build hub && !webhook && !agent

package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/xtulnx/webhook/internal/network"
)

const supportsNetwork = true
const supportsLocalHooks = false
const supportsAgentCommand = false

var networkConfigPath = flag.String("network-config", "", "独立 Hub 组网 YAML 配置路径")

// Shared URL validation uses an empty local prefix; it is not a hub flag.
var hubHookPrefix string
var hooksURLPrefix = &hubHookPrefix

func validateBuildConfigFields(cfg map[string]interface{}) error {
	return validateHubConfigFields(cfg)
}

func runHooksCommand(_ []string, _ io.Writer, stderr io.Writer) int {
	fmt.Fprintln(stderr, "hub 构建不支持 hooks 命令")
	return 2
}
func runAgentCommand(_ []string, _ io.Writer, stderr io.Writer) int {
	fmt.Fprintln(stderr, "hub 构建不支持 agent 命令")
	return 2
}
func registerLocalHookFlags() {}
func initExecutionSettings() error {
	if *shutdownTimeout < 0 {
		return errors.New("shutdown-timeout must be zero or greater")
	}
	return nil
}

type hubServiceRole struct{ hub *network.Hub }

func loadServiceRole() (serviceRole, error) {
	var cfg *network.Config
	var err error
	if *networkConfigPath != "" {
		cfg, err = network.LoadConfig(*networkConfigPath)
	} else if len(inlineNetworkConfig) != 0 {
		cfg, err = network.ParseConfig(inlineNetworkConfig, inlineNetworkBase)
	}
	if err != nil {
		return nil, err
	}
	if cfg == nil || cfg.Mode != "hub" || cfg.Agent != nil {
		return nil, errors.New("hub 构建需要纯 hub 组网配置")
	}
	if err := validateNetworkRoutes(cfg.Hub); err != nil {
		return nil, err
	}
	return &hubServiceRole{hub: network.NewHub(cfg.Hub)}, nil
}
func (*hubServiceRole) usesLocalHooks() bool                    { return false }
func (*hubServiceRole) onlyViaHub() bool                        { return false }
func (*hubServiceRole) standalone() func(context.Context) error { return nil }
func (*hubServiceRole) prepare() error                          { return nil }
func (r *hubServiceRole) handler() (http.Handler, error) {
	return newNetworkHTTPHandler(r.hub, nil, nil), nil
}
func (*hubServiceRole) runAgent(context.Context, *http.Server) bool { return false }
func (r *hubServiceRole) close()                                    { r.hub.Close() }
func (*hubServiceRole) hooks() serviceHooks                         { return noLocalHooks{} }

type noLocalHooks struct{}

func (noLocalHooks) defaultSources()        {}
func (noLocalHooks) load() error            { return nil }
func (noLocalHooks) start() (func(), error) { return func() {}, nil }
func (noLocalHooks) reload()                {}

func serviceStatusSnapshot(now time.Time, hasHub bool) serviceStatusResponse {
	return serviceStatusResponse{Status: serviceHealth(0, 0, hasHub), Version: version, StartedAt: serviceStartedAt.Format(time.RFC3339Nano), UptimeSeconds: int64(now.Sub(serviceStartedAt).Seconds()), Hooks: serviceStatusHooks{Files: []serviceStatusHookFile{}}}
}
func statusHandler(hasHub bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeServiceStatus(w, r, struct {
			Status string `json:"status"`
		}{serviceHealth(0, 0, hasHub)})
	}
}

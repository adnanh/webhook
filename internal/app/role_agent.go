//go:build agent && !hub && !webhook

package app

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/xtulnx/webhook/internal/network"
	"github.com/xtulnx/webhook/internal/networkconfig"
)

const supportsNetwork = true

var networkConfigPath = flag.String("network-config", "", "独立 Agent 组网 YAML 配置路径")

func validateBuildConfigFields(cfg map[string]interface{}) error {
	return validateAgentConfigFields(cfg)
}

type agentServiceRole struct {
	cfg    *network.AgentConfig
	cancel context.CancelFunc
}

func loadServiceRole() (serviceRole, error) {
	var cfg *networkconfig.Config
	var err error
	if *networkConfigPath != "" {
		cfg, err = networkconfig.LoadAgentBuildConfig(*networkConfigPath)
	} else if len(inlineNetworkConfig) != 0 {
		cfg, err = networkconfig.ParseAgentBuildConfig(inlineNetworkConfig, inlineNetworkBase)
	}
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("agent 构建需要 agent 组网配置")
	}
	fields := map[string]interface{}{}
	for name := range configuredServiceFields {
		fields[name] = nil
	}
	flag.Visit(func(f *flag.Flag) { fields[f.Name] = nil })
	if err := validateAgentHookFields(fields, cfg.Agent.WithWebhook); err != nil {
		return nil, err
	}
	return &agentServiceRole{cfg: cfg.Agent}, nil
}
func (r *agentServiceRole) usesLocalHooks() bool { return r.cfg.WithWebhook }
func (*agentServiceRole) onlyViaHub() bool       { return true }
func (r *agentServiceRole) hooks() serviceHooks  { return localHookRuntime{required: r.cfg.WithWebhook} }
func (*agentServiceRole) prepare() error         { return nil }
func (r *agentServiceRole) standalone() func(context.Context) error {
	if r.cfg.WithWebhook {
		return nil
	}
	return func(ctx context.Context) error {
		return network.RunAgent(ctx, r.cfg, network.AgentOptions{Version: version})
	}
}
func (*agentServiceRole) handler() (http.Handler, error) {
	return newHTTPHandler(roleRoutes{registerLocalHooks: registerLocalHookRoutes}), nil
}
func (r *agentServiceRole) runAgent(stop context.Context, server *http.Server) bool {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	options := network.AgentOptions{Version: version, Hooks: networkHookInventory, WebhookHandler: networkWebhookHandler(server.Handler)}
	log.Print("serving hooks only through the network hub")
	runServiceUntilStopped(stop, server, func() error { return network.RunAgent(ctx, r.cfg, options) })
	return true
}
func (r *agentServiceRole) close() {
	if r.cancel != nil {
		r.cancel()
	}
}

// The Agent has no HTTP Admin assembly, flags, authentication or frontend.
// Local Hook management uses CLI and the private runtime control endpoint.
var adminEnabled = new(bool)
var adminURLPrefix = new(string)
var currentAdminAuth = struct{ basePath string }{}

func initAdmin() error                                         { return nil }
func registerAdminRoutes(*mux.Router, bool, func(*mux.Router)) {}

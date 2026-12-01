//go:build !webhook && !hub

package app

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/xtulnx/webhook/internal/network"
)

const supportsNetwork = true

var networkConfigPath = flag.String("network-config", "", "独立 Hub/Agent 组网 YAML 配置路径，优先于总配置中的 network 部分")

func validateBuildConfigFields(map[string]interface{}) error { return nil }

// loadServiceRole assembles the existing full build. Separate builds will
// replace this factory together with their supported implementations.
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
	return &networkServiceRole{config: cfg}, nil
}

type networkServiceRole struct {
	config *network.Config
	hub    *network.Hub
	cancel context.CancelFunc
}

func (r *networkServiceRole) hooks() serviceHooks {
	return localHookRuntime{required: r.usesLocalHooks()}
}

func (r *networkServiceRole) usesLocalHooks() bool {
	return r.config == nil || r.config.Agent != nil && r.config.Agent.WithWebhook
}

func (r *networkServiceRole) onlyViaHub() bool {
	return r.config != nil && r.config.Agent != nil && r.config.Agent.WebhookOnlyViaHub
}

func (r *networkServiceRole) standalone() func(context.Context) error {
	if r.config == nil || r.config.Mode != "agent" || r.config.Agent.WithWebhook {
		return nil
	}
	return func(ctx context.Context) error {
		return network.RunAgent(ctx, r.config.Agent, network.AgentOptions{Version: version})
	}
}

func (r *networkServiceRole) prepare() error {
	if r.config == nil || r.config.Agent == nil || !r.config.Agent.WithWebhook {
		return nil
	}
	if err := prepareWebhookAgent(r.config.Agent); err != nil {
		return err
	}
	if r.onlyViaHub() || *realIPHeader == "" && *trustedProxies == "" {
		*realIPHeader = network.ClientIPHeader
		*trustedProxies = "127.0.0.1,::1"
		return initTrustedProxies()
	}
	return nil
}

func (r *networkServiceRole) handler() (http.Handler, error) {
	if r.config != nil && r.config.Hub != nil {
		if err := validateNetworkRoutes(r.config.Hub); err != nil {
			return nil, err
		}
		r.hub = network.NewHub(r.config.Hub)
	}
	return newNetworkHTTPHandler(r.hub, registerLocalHookRoutes, registerAdminHookRoutes), nil
}

// runAgent keeps the transport alive until the common shutdown path has
// drained accepted requests. An Agent serving exclusively through the Hub owns
// the serving loop; other modes run alongside the common HTTP listener.
func (r *networkServiceRole) runAgent(stopContext context.Context, server *http.Server) bool {
	if r.config == nil || r.config.Agent == nil {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	var provider func() []network.HookInfo
	if r.config.Agent.WithWebhook {
		provider = networkHookInventory
	}
	options := network.AgentOptions{Version: version, Hooks: provider, Downstream: r.hub}
	if r.config.Agent.WithWebhook {
		options.WebhookHandler = networkWebhookHandler(server.Handler)
	}
	serve := func() error { return network.RunAgent(ctx, r.config.Agent, options) }
	if r.onlyViaHub() {
		log.Print("serving hooks only through the network hub")
		runServiceUntilStopped(stopContext, server, serve)
		return true
	}
	go func() {
		if err := serve(); err != nil {
			log.Printf("network agent stopped: %v", err)
		}
	}()
	return false
}

func (r *networkServiceRole) close() {
	if r.cancel != nil {
		r.cancel()
	}
	if r.hub != nil {
		r.hub.Close()
	}
}

func networkWebhookHandler(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		finish, err := serviceExecutions.begin()
		if err != nil {
			http.Error(w, "Service is stopping.", http.StatusServiceUnavailable)
			return
		}
		defer finish()
		prefix := makeBaseURL(hooksURLPrefix) + "/"
		if !strings.HasPrefix(req.URL.Path, prefix) || !network.ValidHookID(strings.TrimPrefix(req.URL.Path, prefix)) {
			http.NotFound(w, req)
			return
		}
		clientIP := net.ParseIP(req.Header.Get(network.ClientIPHeader))
		if clientIP == nil {
			http.Error(w, "invalid network client IP", http.StatusForbidden)
			return
		}
		req = req.WithContext(context.WithValue(req.Context(), networkClientIPKey{}, clientIP.String()))
		handler.ServeHTTP(w, req)
	})
}

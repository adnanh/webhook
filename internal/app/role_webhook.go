//go:build webhook && !agent

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const supportsNetwork = false

func validateBuildConfigFields(cfg map[string]interface{}) error {
	for _, name := range []string{"network", "network-config"} {
		if _, exists := cfg[name]; exists {
			return fmt.Errorf("webhook 构建不支持 %s 配置", name)
		}
	}
	return nil
}

func runAgentCommand(_ []string, _ io.Writer, stderr io.Writer) int {
	fmt.Fprintln(stderr, "webhook 构建不支持 agent 命令")
	return 2
}

func loadServiceRole() (serviceRole, error) {
	if len(inlineNetworkConfig) != 0 {
		return nil, errors.New("webhook 构建不支持 network 配置")
	}
	return webhookServiceRole{}, nil
}

type webhookServiceRole struct{}

func (webhookServiceRole) hooks() serviceHooks { return localHookRuntime{required: true} }

func (webhookServiceRole) usesLocalHooks() bool                        { return true }
func (webhookServiceRole) onlyViaHub() bool                            { return false }
func (webhookServiceRole) standalone() func(context.Context) error     { return nil }
func (webhookServiceRole) prepare() error                              { return nil }
func (webhookServiceRole) runAgent(context.Context, *http.Server) bool { return false }
func (webhookServiceRole) close()                                      {}
func (webhookServiceRole) handler() (http.Handler, error) {
	return newHTTPHandler(roleRoutes{registerLocalHooks: registerLocalHookRoutes, registerHookManagement: registerAdminHookRoutes}), nil
}

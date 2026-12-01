package network

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	nodeHeader    = "X-Webhook-Network-Node"
	roleHeader    = "X-Webhook-Network-Role"
	toHeader      = "X-Webhook-Network-To"
	sessionHeader = "X-Webhook-Network-Session"
	controlLimit  = 1 << 20
	openTimeout   = 10 * time.Second
	maxHops       = 4
)

type controlMessage struct {
	Info        *AgentInfo `json:"info,omitempty"`
	Type        string     `json:"type"`
	Services    []string   `json:"services,omitempty"`
	UDPServices []string   `json:"udp_services,omitempty"`
	Hooks       []HookInfo `json:"hooks,omitempty"`
	Session     string     `json:"session,omitempty"`
	Service     string     `json:"service,omitempty"`
	Hops        int        `json:"hops,omitempty"`
	ShareKey    string     `json:"share_key,omitempty"`
	ShareBasic  bool       `json:"share_basic,omitempty"`
	ShareUpload bool       `json:"share_upload,omitempty"`
	ShareLinkID *string    `json:"share_link_id,omitempty"`
	ShareNames  []string   `json:"share_names,omitempty"`
	ShareBase   string     `json:"share_base,omitempty"`
}

// HookInfo contains only the metadata needed for early filtering at the hub.
// The agent remains responsible for evaluating the complete hook rules.
type HookInfo struct {
	ID         string   `json:"id"`
	Methods    []string `json:"methods,omitempty"`
	IPRequired []string `json:"ip_required,omitempty"`
	AllowIPs   []string `json:"allow_ips,omitempty"`
	DenyIPs    []string `json:"deny_ips,omitempty"`
}

// AgentInfo is self-reported by an authenticated node, not an attestation.
type AgentInfo struct {
	Version   string     `json:"version"`
	OS        string     `json:"os"`
	Arch      string     `json:"arch"`
	Temporary bool       `json:"temporary"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

const ClientIPHeader = "X-Webhook-Network-Client-IP"
const OriginalURIHeader = "X-Webhook-Network-Original-URI"

// Only full can supply a downstream Hub for cascade routing.
type downstreamHub interface {
	HooksForNode(string) []HookInfo
	openPipe(context.Context, string, string, int) (net.Conn, error)
}

func removeHopHeaders(header http.Header) {
	for _, value := range header.Values("Connection") {
		for _, name := range strings.Split(value, ",") {
			header.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		header.Del(name)
	}
}

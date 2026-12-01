package network

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"path"
	"strings"
)

const ShareDownloadHeader = "X-Webhook-Share-Download"
const ShareIndexHeader = "X-Webhook-Share-Index"
const ShareIndexCSP = "sandbox allow-downloads; default-src 'none'; base-uri 'none'; form-action 'none'"
const ShareBasicChallenge = `Basic realm="webhook share", charset="UTF-8"`

// SharePreviewType returns the media type for files eligible for browser preview.
func SharePreviewType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".text", ".md", ".markdown", ".yaml", ".yml", ".properties", ".ini", ".conf", ".cfg", ".toml", ".log", ".csv", ".tsv", ".jsonl", ".ndjson":
		return "text/plain; charset=utf-8"
	case ".json":
		return "application/json"
	case ".pdf":
		return "application/pdf"
	case ".png":
		return "image/png"
	case ".apng":
		return "image/apng"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	case ".ico":
		return "image/x-icon"
	default:
		return ""
	}
}

func shareProof(key []byte, name string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, name)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func shareLinkID(key []byte, name string, basic bool, customID *string) string {
	if customID != nil {
		return *customID
	}
	if basic {
		// The short ID identifies the temporary session. The agent checks Basic Auth.
		return base64.RawURLEncoding.EncodeToString(key[:16])
	}
	return shareProof(key, name)
}

func shareLinks(server, base, node string, key []byte, basic bool, customID *string, names []string) []string {
	if base == "" {
		base = strings.TrimSuffix(SharePath, "/")
	}
	if strings.HasPrefix(base, "/") {
		scheme, rest, _ := strings.Cut(server, "://")
		if scheme == "wss" {
			scheme = "https"
		} else {
			scheme = "http"
		}
		base = scheme + "://" + rest + base
	}
	links := make([]string, 0, len(names))
	for _, name := range names {
		prefix := base + "/" + node
		if id := shareLinkID(key, name, basic, customID); id != "" {
			prefix += "/" + id
		}
		links = append(links, prefix+"/"+name)
	}
	return links
}

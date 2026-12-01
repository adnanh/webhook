//go:build !agent

package network

import (
	"encoding/binary"
	"time"
)

func (h *Hub) consumeNonce(id string, nonce []byte) bool {
	now := time.Now()
	stamp := int64(binary.BigEndian.Uint64(nonce[:8]))
	if stamp < now.Unix()-60 || stamp > now.Unix()+60 {
		return false
	}
	key := id + ":" + string(nonce)
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.After(h.nextPrune) {
		for k, expiry := range h.replays {
			if !now.Before(expiry) {
				delete(h.replays, k)
			}
		}
		h.nextPrune = now.Add(time.Second)
	}
	if _, used := h.replays[key]; used || len(h.replays) >= 65536 {
		return false
	}
	h.replays[key] = time.Unix(stamp+61, 0)
	return true
}

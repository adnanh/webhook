//go:build !agent

package network

import "time"

// detachControlLocked affects only this registration, never another share or a
// newer connection which has replaced it. Unexpected loss keeps its reservation
// for reconnect; explicit unregister releases it before the acknowledgement.
func (h *Hub) detachControlLocked(node string, control *controlConn, release bool) {
	current := h.controls[node] == control
	if current {
		delete(h.controls, node)
	}
	now := time.Now().UTC()
	if slot := control.shareSlot; slot != nil && slot.control == control {
		for i, registered := range h.shares[node] {
			if registered != slot {
				continue
			}
			current = true
			slot.disconnected = now
			if release {
				slots := h.shares[node]
				copy(slots[i:], slots[i+1:])
				slots[len(slots)-1] = nil
				if len(slots) == 1 {
					delete(h.shares, node)
				} else {
					h.shares[node] = slots[:len(slots)-1]
				}
				slot.control = nil
			}
			break
		}
	}
	for id, session := range h.sessions {
		// A forward listener can accept a stream before its control registers.
		// Its signed process identity still permits precise cleanup afterwards.
		earlySource := current && session.sourceControl == nil && control.identity != "" &&
			session.sourceID == node && session.sourceIdentity == control.identity
		if session.control == control || session.sourceControl == control || earlySource {
			h.closeSessionLocked(id, session)
		}
	}
	if current && h.nodeControlLocked(node) == nil {
		state := control.status
		state.Status = "offline"
		state.DisconnectedAt = &now
		h.states[node] = state
	}
}

func (h *Hub) closeSessionLocked(id string, session *pendingSession) {
	if h.sessions[id] == session {
		delete(h.sessions, id)
	}
	if session.closed != nil {
		select {
		case <-session.closed:
		default:
			close(session.closed)
		}
	}
	if session.source != nil {
		_ = session.source.Close()
	}
	if session.pipe != nil {
		_ = session.pipe.Close()
	}
	if session.target != nil {
		_ = session.target.Close()
	}
}

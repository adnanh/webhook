package network

import (
	"time"

	"github.com/gorilla/websocket"
)

const controlShutdownTimeout = 2 * time.Second

// WriteControl is safe alongside a data writer. The deadline bounds shutdown
// even when the peer or an in-progress writer is no longer making progress.
func closeWebSocket(conn *websocket.Conn, code int, reason string, deadline time.Time) {
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), deadline)
	_ = conn.Close()
}

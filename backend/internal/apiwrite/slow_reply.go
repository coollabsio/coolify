package apiwrite

import (
	"net/http"
	"time"
)

// SlowReply moves the write deadline of the connection, for a handler that
// waits for a provider longer than http.Server.WriteTimeout.
func (c *Call) SlowReply(limit time.Duration) {
	// A test recorder has no deadline.
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(limit))
}

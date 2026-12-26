package auth

import (
	"app/internal/apiwrite"
	"app/internal/identity"
	"app/internal/webauth"
)

func handOver(c *webauth.Context, u *apiwrite.Unit, user int64, reason string) (*identity.RemovedAccess, error) {
	return identity.RemoveAccess(u, user, reason, c.App.Timestamp())
}

// finishHandover does what RemoveAccess leaves for the time after its transaction.
func finishHandover(c *webauth.Context, h *identity.RemovedAccess) error {
	if h == nil {
		return nil
	}
	for _, context := range h.Audits {
		c.Audit("system.api_token.revoked", "info", context)
	}
	if len(h.Forget) == 0 {
		return nil
	}
	return c.App.Forget(c, h.Forget...)
}

package auth

import (
	"app/internal/apiwrite"
	"app/internal/webauth"
)

// handOver removes every way into an account that an earlier holder could have set up: passkeys, two-factor
// authentication, remember-me cookies, API tokens, and the invitations and other members of the personal team.
func handOver(c *webauth.Context, u *apiwrite.Unit, user int64, reason string) (*webauth.RemovedAccess, error) {
	return webauth.RemoveAccess(u, user, reason, c.App.Timestamp())
}

func finishHandover(c *webauth.Context, h *webauth.RemovedAccess) error {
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

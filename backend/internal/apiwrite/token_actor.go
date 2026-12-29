package apiwrite

import (
	"net/http"

	"app/internal/access"
)

// ActingAsToken is a service whose InTx works for the token of a request that is not one Call, as the MCP server needs.
func (s *Service) ActingAsToken(r *http.Request, p access.Principal) *Service {
	acting := *s
	acting.actor = &actor{R: r, P: p}
	return &acting
}

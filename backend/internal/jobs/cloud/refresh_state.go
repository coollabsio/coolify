package cloud

import (
	"context"

	"app/internal/live"
	"app/internal/serverstate"
)

// RefreshState is Server::refreshCloudProviderState() for a web page. It returns the status at the provider, or nil for
// a server without a cloud server or token.
func RefreshState(ctx context.Context, d *live.Deps, s *serverstate.Server) (any, error) {
	return refresh(ctx, d, s)
}

package storages

import (
	"context"

	"app/internal/remote"
)

// BindPath is composeBindHostPath(): the path on the server of a storage that the Compose file mounts.
func (f *File) BindPath(ctx context.Context, server *remote.Server) (string, error) {
	return f.bindPath(ctx, f.On(server))
}

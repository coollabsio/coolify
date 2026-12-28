package dockerconf

import (
	"context"

	"app/models"
)

// Resolve is resolvedStoragePath(): Locate, and a check on the server that no symbolic link takes the path to another
// place.
func (f Files) Resolve(ctx context.Context, volume *models.LocalFileVolume) (string, error) {
	t, err := f.target(ctx, volume)
	if err == nil && (t.directory != "" || !volume.IsDirectory) {
		err = f.confine(ctx, t)
	}
	return t.path, err
}

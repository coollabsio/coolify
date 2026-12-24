package dockerconf

import (
	"context"

	"app/internal/apiwrite"
)

// Resolve is resolvedStoragePath(): Locate, and a check on the server that no symbolic link takes the path to another
// place.
func (f Files) Resolve(ctx context.Context, volume *apiwrite.Record) (string, error) {
	t, err := f.target(ctx, volume)
	if err == nil && (t.directory != "" || !apiwrite.Bool(volume.Raw("is_directory"))) {
		err = f.confine(ctx, t)
	}
	return t.path, err
}

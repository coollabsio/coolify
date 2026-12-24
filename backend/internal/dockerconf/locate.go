package dockerconf

import (
	"context"

	"app/internal/apiwrite"
)

// Locate is contentPathOnServer(). It does not check the path on the server.
func (f Files) Locate(ctx context.Context, volume *apiwrite.Record) (string, error) {
	t, err := f.target(ctx, volume)
	return t.path, err
}

// States is remoteFileStates(): missing, file, directory, empty-directory, other, or unknown for a failed check.
func (f Files) States(ctx context.Context, paths ...string) ([]string, error) {
	return f.states(ctx, paths...)
}

// StaysInside is assertRemotePathStaysInResourceDirectory(). A path outside the resource directories is not checked.
func (f Files) StaysInside(ctx context.Context, path string) error {
	normalized, err := NormalizePath(path)
	if err != nil {
		return err
	}
	if directory := f.containing(normalized); directory != "" {
		return f.AssertConfined(ctx, directory, path)
	}
	return nil
}

package dockerconf

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/remote"
)

// Load is loadStorageOnServer() without the save: it gives the content of a storage that is a file on the server, and
// nil when the server has no file there.
func (f Files) Load(ctx context.Context, volume *apiwrite.Record) (*string, error) {
	if apiwrite.Bool(volume.Raw("is_host_file")) {
		return nil, nil
	}
	t, err := f.target(ctx, volume)
	if err != nil {
		return nil, err
	}
	// PHP checks a directory outside the resource directory only when it writes it.
	if t.directory != "" || !apiwrite.Bool(volume.Raw("is_directory")) {
		if err := f.confine(ctx, t); err != nil {
			return nil, err
		}
	}
	quoted := remote.Quote(t.path)
	found, err := f.run(ctx, false, "test -f "+quoted+" && echo OK || echo NOK")
	if err != nil || found != "OK" {
		return nil, err
	}
	text, err := f.read(ctx, quoted)
	return &text, err
}

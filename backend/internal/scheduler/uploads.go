package scheduler

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"app/internal/live"
)

func storageDir(d *live.Deps) string {
	return cmp.Or(os.Getenv("COOLIFY_STORAGE_PATH"), filepath.Join(d.Instance.Root, "storage"))
}

const uploadAge = time.Hour

// cleanupUploads is App\Jobs\CleanupLivewireTemporaryUploads. The files are local to one node. A root handle keeps the
// deletion inside the directory.
func cleanupUploads(ctx context.Context, d *live.Deps) error {
	root, err := os.OpenRoot(filepath.Join(storageDir(d), "app/livewire-tmp"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	cutoff := d.Now().Add(-uploadAge).Unix()
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil // Livewire can delete a file after it was listed.
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.ModTime().Unix() >= cutoff {
			return nil
		}
		if err == nil {
			err = root.Remove(path)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}

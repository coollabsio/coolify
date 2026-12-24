package backupstorage

import (
	"context"

	"app/internal/remote"
)

// PrepareDownload gives the helper container of a restore access to the storage, and returns the command that
// downloads the object to target in the container.
func (t *Transfer) PrepareDownload(ctx context.Context, key, target string) (string, error) {
	if t.Storage.UsesCurl() {
		return t.CurlDownload(ctx, key, target)
	}
	if err := t.PinAddress(ctx); err != nil {
		return "", err
	}
	if err := t.setAlias(ctx, "s3temp"); err != nil {
		return "", err
	}
	return "docker exec " + remote.Quote(t.Container) + " mc cp" + t.Resolve + " " + remote.Quote("s3temp/"+t.Storage.Bucket+"/"+key) + " " + target, nil
}

package migrations

import (
	"context"

	"app/internal/phpvalue"
)

func trimS3StorageCredentials(ctx context.Context) error {
	return trimS3Credentials(newRun(ctx))
}

func trimS3Credentials(r *run) error {
	return r.change("s3_storages", "key secret endpoint bucket region", "", func(storage row) changes {
		c := changes{}
		for _, column := range []string{"endpoint", "bucket", "region"} {
			if trimmed := phpvalue.Trim(storage.text(column)); trimmed != storage.text(column) {
				c[column] = trimmed
			}
		}
		for _, column := range []string{"key", "secret"} {
			if !storage[column].Valid {
				continue
			}
			plain, ok := r.decrypt(storage.text(column))
			if !ok {
				r.Log("Could not decrypt the %s of S3 storage %s.", column, storage.text("id"))
			} else if trimmed := phpvalue.Trim(plain); trimmed != plain {
				c[column] = r.encrypt(trimmed)
			}
		}
		return c
	})
}

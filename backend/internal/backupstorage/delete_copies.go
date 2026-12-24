package backupstorage

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/live"
)

// ErrNoStorage is the message for a copy in a storage that no longer exists.
var ErrNoStorage = errors.New("The S3 storage used by an existing backup is unavailable.")

// DeleteCopies is deleteS3Copies(): it deletes the file of an execution from each storage that still has a copy. The copies
// that are gone stay marked after a failure.
func (k Kind) DeleteCopies(ctx context.Context, d *live.Deps, execution int64) error {
	var name string
	if err := d.DB.QueryRowContext(ctx, "SELECT coalesce(filename,'') FROM "+k.Executions+" WHERE id=$1", execution).Scan(&name); err != nil {
		return err
	}
	var copies []*apiwrite.Record
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		copies, err = u.List(k.Replica, "id", "execution_id=$1 AND s3_uploaded AND NOT s3_storage_deleted", execution)
		return err
	}); err != nil {
		return err
	}
	remove := func() error {
		for _, copy := range copies {
			storages, err := Load(ctx, d, "id", "id=$1", copy.Raw("s3_storage_id"))
			if err != nil {
				return err
			}
			if len(storages) == 0 {
				return ErrNoStorage
			}
			if strings.TrimSpace(name) != "" {
				if err := storages[0].DeleteObjects(ctx, d, []string{name}); err != nil {
					return err
				}
			}
			if err := k.MarkDeleted(ctx, d, []int64{copy.ID()}); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.Join(remove(), k.RefreshSummary(ctx, d, execution))
}

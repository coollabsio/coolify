package apiwrite

import (
	"errors"
	"strings"

	"app/internal/phpvalue"
)

func init() {
	RegisterMutator("local_persistent_volume", "mount_path", func(_ *Unit, _ *Record, value any) (any, error) {
		return rooted(String(value)), nil
	})
	RegisterMutator("local_persistent_volume", "host_path", func(_ *Unit, _ *Record, value any) (any, error) {
		if !Bool(value) {
			return value, nil
		}
		return rooted(String(value)), nil
	})
	RegisterHook("local_persistent_volume", "deleting", func(u *Unit, rec *Record) error {
		found, err := u.Exists("scheduled_volume_backups WHERE backupable_type=$1 AND backupable_id=$2", rec.Model.Class, rec.ID())
		if err == nil && found {
			err = errors.New("delete the backup schedule and the archives of the volume before the volume")
		}
		return err
	})
}

// rooted is str($path)->trim()->start('/').
func rooted(path string) string { return "/" + strings.TrimLeft(phpvalue.StrTrim(path), "/") }

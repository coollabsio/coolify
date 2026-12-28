package storages

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/models"
)

func init() {
	apiwrite.RegisterMutator(kind, "fs_path", func(_ *apiwrite.Unit, volume *apiwrite.Record, value any) (any, error) {
		sum := sha256.Sum256([]byte(apiwrite.String(value)))
		volume.SetRaw("fs_path_hash", hex.EncodeToString(sum[:]))
		return value, nil
	})
	apiwrite.RegisterHook(kind, "created", created)
	apiwrite.RegisterHook(kind, "deleting", func(u *apiwrite.Unit, volume *apiwrite.Record) error {
		found, err := models.Exists[models.ScheduledVolumeBackup](u.Ctx, "backupable_type=$1 AND backupable_id=$2", morph, volume.ID())
		if err == nil && found {
			err = errors.New("delete the backup schedule and the archives of the directory before the directory")
		}
		return err
	})
}

func created(u *apiwrite.Unit, volume *apiwrite.Record) error {
	if apiwrite.Bool(volume.Raw("is_host_file")) {
		return nil
	}
	storage, err := models.Of[models.LocalFileVolume](volume)
	if err != nil {
		return err
	}
	file, err := Of(u, storage)
	if err != nil {
		return err
	}
	if file == nil {
		return errors.New("the file storage has no resource")
	}
	// A token with only the write permission can save a Compose file, so its mounts wait for the next deployment.
	if file.UsesBindSource() {
		if err := volume.Set("pending_initialization", true); err != nil {
			return err
		}
		return u.SaveQuietly(volume)
	}
	if !file.IsOutside() {
		Write(u, volume.ID())
	}
	return nil
}

// Write starts the job that writes the storage on its servers after the commit.
func Write(u *apiwrite.Unit, volume int64) {
	u.Dispatch(handoff.Job{Class: `App\Jobs\ServerStorageSaveJob`, Args: handoff.Args{"localFileVolume": handoff.Model("LocalFileVolume", volume)}})
}

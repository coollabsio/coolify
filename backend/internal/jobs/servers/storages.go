package servers

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/storages"
	"app/models"
)

func init() {
	live.Register("ServerStorageSaveJob", saveStorage, live.Options{})
	live.Register("ServerFilesFromServerJob", refreshStorages, live.Options{Unique: &live.Unique{UntilProcessing: true, For: 10 * time.Minute, ID: resourceKey}})
}

func saveStorage(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ LocalFileVolume handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		volume, err := models.Find[models.LocalFileVolume](u.Ctx, args.LocalFileVolume.ID)
		if err != nil {
			return err
		}
		if volume == nil {
			return live.ErrMissingModel
		}
		file, err := storages.Of(u, volume)
		if err != nil {
			return err
		}
		if file == nil {
			return errors.New("the resource of the storage no longer exists")
		}
		if err := file.Save(); err != nil {
			return err
		}
		if !volume.PendingInitialization {
			return nil
		}
		return models.UpdateQuietly(u.Ctx, volume, apiwrite.M("pending_initialization", false))
	})
}

type resourceArgs struct{ Resource handoff.ModelRef }

func resourceKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args resourceArgs
	err := json.Unmarshal(raw, &args)
	return `App\Models\` + args.Resource.Model + ":" + apiwrite.String(args.Resource.ID), err
}

var resourceKinds = map[string]string{"Application": "application", "ServiceApplication": "service_application", "ServiceDatabase": "service_database"}

func refreshStorages(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args resourceArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	kind := resourceKinds[args.Resource.Model]
	if kind == "" {
		return errors.New("the job has an unknown resource")
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		resources, err := u.List(kind, "id", "id=$1", args.Resource.ID)
		if err != nil {
			return err
		}
		if len(resources) == 0 {
			return live.ErrMissingModel
		}
		resource := resources[0]
		owner := resource
		if kind != "application" {
			services, err := u.List("service", "id", "id=$1", resource.Raw("service_id"))
			if err != nil {
				return err
			}
			if len(services) == 0 {
				return errors.New("the service of the resource no longer exists")
			}
			owner = services[0]
		}
		return storages.Refresh(u, resource, owner)
	})
}

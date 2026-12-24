package deploysvc

import (
	"context"
	"encoding/json"
	"errors"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/loadcompose"
)

func init() { live.RegisterAction(`Application\LoadComposeFile`, loadComposeFile) }

func loadComposeFile(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Application handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := loadcompose.Load(ctx, &loadcompose.Deps{DB: d.DB, Remote: d.Remote, HTTP: d.HTTP, Write: d.Write, Cache: stops(d).Cache}, args.Application.ID)
	switch {
	case errors.Is(err, loadcompose.ErrNotFound):
		return live.ErrMissingModel
	case errors.Is(err, loadcompose.ErrOldParser):
		return live.ErrRunInPHP
	}
	return err
}

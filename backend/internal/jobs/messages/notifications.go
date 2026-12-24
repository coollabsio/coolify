package messages

import (
	"context"
	"encoding/json"

	"app/internal/live"
	"app/internal/notify"
)

func init() {
	for _, name := range notify.Classes() {
		live.RegisterNotification(name, func(ctx context.Context, d *live.Deps, args json.RawMessage) error {
			return notify.Notify(ctx, d, name, args)
		}, notify.Options(name))
	}
}

package messages

import (
	"context"

	"app/internal/live"
)

// PullTemplates loads the service templates of the release channel.
func PullTemplates(ctx context.Context, d *live.Deps) error { return pullTemplates(ctx, d) }

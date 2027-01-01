package instanceupdate

import (
	"context"

	"app/internal/live"
)

// RefreshLocal is the schedule versions:refresh-local. Each node of Coolify Cloud reads its own versions.json, and no
// update check runs there.
func RefreshLocal(ctx context.Context, d *live.Deps) error {
	_, _, err := refresh(ctx, d, 3)
	return err
}

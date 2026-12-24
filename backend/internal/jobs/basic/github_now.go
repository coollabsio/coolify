package basic

import (
	"context"
	"encoding/json"

	"app/internal/handoff"
	"app/internal/live"
)

// RefreshGithubPermissions is GithubAppPermissionJob::dispatchSync().
func RefreshGithubPermissions(ctx context.Context, d *live.Deps, app int64) error {
	raw, err := json.Marshal(handoff.Args{"github_app": handoff.Model("GithubApp", app)})
	if err != nil {
		return err
	}
	return githubAppPermission(ctx, d, raw)
}

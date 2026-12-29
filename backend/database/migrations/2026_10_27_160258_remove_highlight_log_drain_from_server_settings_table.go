package migrations

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/handoff"

	"go.laravel.com/schema"
)

func removeHighlightLogDrainFromServerSettingsTable(ctx context.Context) error {
	if has, err := schema.HasColumn(ctx, "server_settings", "is_logdrain_highlight_enabled"); err != nil {
		return err
	} else if has {
		if err := stopHighlightDrains(newRun(ctx)); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
			table.DropColumn("is_logdrain_highlight_enabled", "logdrain_highlight_project_id")
		}); err != nil {
			return err
		}
	}
	return nil
}

func stopHighlightDrains(r *run) error {
	u, err := r.unit()
	if err != nil {
		return err
	}
	servers, err := u.List("server", "id", "id IN (SELECT server_id FROM server_settings WHERE is_logdrain_highlight_enabled = true)")
	if err != nil {
		return err
	}
	for _, server := range servers {
		if !apiwrite.TransferredAway(server) {
			u.Dispatch(handoff.Job{Class: `App\Actions\Server\StopLogDrain`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		}
	}
	return nil
}

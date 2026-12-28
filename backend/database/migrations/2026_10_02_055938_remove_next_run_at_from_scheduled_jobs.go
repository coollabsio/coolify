package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeNextRunAtFromScheduledJobs(ctx context.Context) error {
	if has, err := schema.HasColumn(ctx, "scheduled_database_backups", "next_run_at"); err != nil {
		return err
	} else if has {
		if err := exec(ctx, `drop index "scheduled_database_backups_enabled_next_run_at_index"`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
			table.DropColumn("next_run_at")
		}); err != nil {
			return err
		}
	}
	if has, err := schema.HasColumn(ctx, "scheduled_tasks", "next_run_at"); err != nil {
		return err
	} else if has {
		if err := exec(ctx, `drop index "scheduled_tasks_enabled_next_run_at_index"`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "scheduled_tasks", func(table *schema.Blueprint) {
			table.DropColumn("next_run_at")
		}); err != nil {
			return err
		}
	}
	if has, err := schema.HasColumn(ctx, "scheduled_volume_backups", "next_run_at"); err != nil {
		return err
	} else if has {
		if err := exec(ctx, `drop index "scheduled_volume_backups_enabled_next_run_at_index"`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "scheduled_volume_backups", func(table *schema.Blueprint) {
			table.DropColumn("next_run_at")
		}); err != nil {
			return err
		}
	}
	if has, err := schema.HasColumn(ctx, "server_settings", "docker_cleanup_next_run_at"); err != nil {
		return err
	} else if has {
		if err := exec(ctx, `drop index "server_settings_docker_cleanup_next_run_at_index"`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
			table.DropColumn("docker_cleanup_next_run_at")
		}); err != nil {
			return err
		}
	}
	if has, err := schema.HasTable(ctx, "scheduled_job_states"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "scheduled_job_states", func(table *schema.Blueprint) {
			table.ID()
			table.String("uuid").Unique()
			table.String("schedule_key").Unique()
			table.TimestampTZ("last_scheduled_for").Nullable()
			table.Timestamps()
		}); err != nil {
			return err
		}
	}
	return nil
}

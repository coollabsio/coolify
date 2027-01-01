package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGithubRunnerExecutionsTable(ctx context.Context) error {
	return schema.Create(ctx, "github_runner_executions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("github_app_id").Constrained().CascadeOnDelete()
		table.ForeignID("github_runner_config_id").Nullable().Constrained().NullOnDelete()
		table.ForeignID("server_id").Nullable().Constrained().NullOnDelete()
		table.String("status").Default("queued")
		table.ForeignID("trigger_workflow_job_id")
		table.ForeignID("workflow_job_id").Nullable()
		table.String("workflow_job_html_url").Nullable()
		table.String("workflow_name").Nullable()
		table.String("job_name").Nullable()
		table.String("repository_full_name").Nullable()
		table.JSON("labels").Nullable()
		table.String("runner_name").Nullable()
		table.ForeignID("runner_id").Nullable()
		table.String("conclusion").Nullable()
		table.Text("error_message").Nullable()
		table.SmallInteger("provision_attempts").Default(0)
		table.Timestamp("queued_at").Nullable()
		table.Timestamp("ready_at").Nullable()
		table.Timestamp("started_at").Nullable()
		table.Timestamp("completed_at").Nullable()
		table.Timestamps()
		table.Unique("github_app_id", "trigger_workflow_job_id")
		table.Index("github_app_id", "runner_name")
		table.Index("github_app_id", "status")
		table.Index("github_runner_config_id", "status")
	})
}

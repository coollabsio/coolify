package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGitSshKnownHostsToNodeWorkloadsTable(ctx context.Context) error {
	return schema.Alter(ctx, "node_workloads", func(table *schema.Blueprint) {
		table.Text("git_ssh_known_hosts").Nullable()
	})
}

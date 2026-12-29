package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGitSshKnownHostsToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("git_ssh_known_hosts").Nullable()
	})
}

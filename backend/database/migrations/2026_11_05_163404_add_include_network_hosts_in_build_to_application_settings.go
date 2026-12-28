package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIncludeNetworkHostsInBuildToApplicationSettings(ctx context.Context) error {
	return addMissing(ctx, "application_settings", "include_network_hosts_in_build", func(table *schema.Blueprint) {
		table.Boolean("include_network_hosts_in_build").Default(true)
	})
}

package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLoadBalancerToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("load_balancer_strategy").Default("round_robin")
		table.Boolean("is_sticky_session_enabled").Default(false)
		table.String("sticky_session_cookie_name").Default("lb")
		table.Integer("sticky_session_max_age").Nullable()
	})
}

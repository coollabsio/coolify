package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateDb(ctx context.Context) error {
	return optional(ctx, func(ctx context.Context) error {
		if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
			table.DropColumn("docker_compose_pr_location", "docker_compose_pr", "docker_compose_pr_raw")
		}); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
			table.DropColumn("lemon_subscription_id", "lemon_order_id", "lemon_product_id", "lemon_variant_id", "lemon_variant_name", "lemon_customer_id", "lemon_status", "lemon_renews_at", "lemon_update_payment_menthod_url", "lemon_trial_ends_at", "lemon_ends_at")
		}); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
			table.String("uuid").Nullable()
		}); err != nil {
			return err
		}
		if err := exec(ctx, `update "environment_variables" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24), "updated_at" = date_trunc('second', now())`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
			table.String("uuid").Change()
		}); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
			table.Integer("metrics_history_days").Default(7).Change()
		}); err != nil {
			return err
		}
		return exec(ctx, `update "server_settings" set "metrics_history_days" = 7`)
	})
}

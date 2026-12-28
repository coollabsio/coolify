package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPreserveComposeNullToEnvironmentVariables(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("preserve_compose_null").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "environment_variables" set "preserve_compose_null" = true where "value" is null and ("resourceable_type" = 'App\Models\Service' or ("resourceable_type" = 'App\Models\Application' and "resourceable_id" in (select "id" from "applications" where "build_pack" = 'dockercompose')))`)
}

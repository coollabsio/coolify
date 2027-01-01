package migrations

import "context"

func removeDuplicateNixpacksNodeVersionEnvironmentVariables(ctx context.Context) error {
	return exec(ctx, `
delete from "environment_variables" where "id" in (
    select "id" from (
        select "id", row_number() over (partition by "resourceable_id", "is_preview" order by "updated_at" desc, "id" desc) as "position" from "environment_variables"
        where "resourceable_type" = 'App\Models\Application' and "key" = 'NIXPACKS_NODE_VERSION'
    ) as "copies" where "position" > 1
)
`)
}

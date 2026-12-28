package migrations

import "context"

func promoteFirstTeamMemberWhenTeamHasNoOwner(ctx context.Context) error {
	return exec(ctx, `
update "team_user" set "role" = 'owner', "updated_at" = date_trunc('second', now()) where "id" in (
    select distinct on ("team_id") "team_user"."id" from "team_user" join "teams" on "teams"."id" = "team_user"."team_id"
    where not exists (select 1 from "team_user" as "owners" where "owners"."team_id" = "teams"."id" and "owners"."role" = 'owner')
    order by "team_id", case when "role" = 'admin' then 0 else 1 end, "team_user"."created_at", "team_user"."id"
)
`)
}

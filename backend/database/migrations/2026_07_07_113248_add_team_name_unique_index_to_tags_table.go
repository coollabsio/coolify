package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTeamNameUniqueIndexToTagsTable(ctx context.Context) error {
	if has, err := schema.HasIndex(ctx, "tags", "tags_team_id_name_unique"); err != nil {
		return err
	} else if !has {
		if err := exec(ctx, `
create temporary table "duplicate_tags" on commit drop as
    select "id", "keep_id" from (
        select "id", min("id") over (partition by "team_id", "name") as "keep_id" from "tags" where "team_id" is not null
    ) as "tags" where "id" != "keep_id"
`); err != nil {
			return err
		}
		if err := exec(ctx, `
insert into "taggables" ("tag_id", "taggable_id", "taggable_type")
    select distinct "keep_id", "taggable_id", "taggable_type" from "taggables" join "duplicate_tags" on "duplicate_tags"."id" = "tag_id"
    except select "tag_id", "taggable_id", "taggable_type" from "taggables"
`); err != nil {
			return err
		}
		if err := exec(ctx, `delete from "taggables" where "tag_id" in (select "id" from "duplicate_tags")`); err != nil {
			return err
		}
		if err := exec(ctx, `delete from "tags" where "id" in (select "id" from "duplicate_tags")`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "tags", func(table *schema.Blueprint) {
			table.Unique("team_id", "name")
		}); err != nil {
			return err
		}
	}
	return nil
}

-- unless index tags_team_id_name_unique
create temporary table "duplicate_tags" on commit drop as
    select "id", "keep_id" from (
        select "id", min("id") over (partition by "team_id", "name") as "keep_id" from "tags" where "team_id" is not null
    ) as "tags" where "id" != "keep_id";
insert into "taggables" ("tag_id", "taggable_id", "taggable_type")
    select distinct "keep_id", "taggable_id", "taggable_type" from "taggables" join "duplicate_tags" on "duplicate_tags"."id" = "tag_id"
    except select "tag_id", "taggable_id", "taggable_type" from "taggables";
delete from "taggables" where "tag_id" in (select "id" from "duplicate_tags");
delete from "tags" where "id" in (select "id" from "duplicate_tags");
alter table "tags" add constraint "tags_team_id_name_unique" unique ("team_id", "name");
-- end

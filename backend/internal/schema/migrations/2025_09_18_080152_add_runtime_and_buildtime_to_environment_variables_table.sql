alter table "environment_variables" add column "is_runtime" boolean not null default '1';
alter table "environment_variables" add column "is_buildtime" boolean not null default '1';
update "environment_variables" set "is_runtime" = false, "is_buildtime" = true where "is_buildtime_only" = true;
update "environment_variables" set "is_runtime" = true, "is_buildtime" = true where "is_buildtime_only" = false;
alter table "environment_variables" drop column "is_buildtime_only";

alter table "environment_variables" add column "preserve_compose_null" boolean not null default '0';
update "environment_variables" set "preserve_compose_null" = true where "value" is null and ("resourceable_type" = 'App\Models\Service' or ("resourceable_type" = 'App\Models\Application' and "resourceable_id" in (select "id" from "applications" where "build_pack" = 'dockercompose')));

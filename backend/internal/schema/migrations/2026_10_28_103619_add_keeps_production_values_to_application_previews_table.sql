alter table "application_previews" add column "keeps_production_values" boolean not null default '0';
update "application_previews" set "keeps_production_values" = true;

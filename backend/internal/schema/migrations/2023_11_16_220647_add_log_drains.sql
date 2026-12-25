alter table "server_settings" add column "is_logdrain_newrelic_enabled" boolean not null default '0';
alter table "server_settings" add column "logdrain_newrelic_license_key" varchar(255) null;
alter table "server_settings" add column "logdrain_newrelic_base_uri" varchar(255) null;
alter table "server_settings" add column "is_logdrain_highlight_enabled" boolean not null default '0';
alter table "server_settings" add column "logdrain_highlight_project_id" varchar(255) null;
alter table "server_settings" add column "is_logdrain_axiom_enabled" boolean not null default '0';
alter table "server_settings" add column "logdrain_axiom_dataset_name" varchar(255) null;
alter table "server_settings" add column "logdrain_axiom_api_key" varchar(255) null;

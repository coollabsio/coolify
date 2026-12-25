alter table "project_settings" drop column "wildcard_domain";
alter table "server_settings" add column "wildcard_domain" varchar(255) null;

alter table "server_settings" add column "server_role" varchar(255) null default 'both';
update "server_settings" set "server_role" = 'build' where "is_build_server" = true;

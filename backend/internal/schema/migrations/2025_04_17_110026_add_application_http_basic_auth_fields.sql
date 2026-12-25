alter table "applications" add column "is_http_basic_auth_enabled" boolean not null default '0';
alter table "applications" add column "http_basic_auth_username" varchar(255) null;
alter table "applications" add column "http_basic_auth_password" varchar(255) null;

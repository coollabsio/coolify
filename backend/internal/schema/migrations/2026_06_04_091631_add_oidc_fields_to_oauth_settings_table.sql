alter table "oauth_settings" add column "custom_label" varchar(255) null;
alter table "oauth_settings" add column "scopes" varchar(255) null;
alter table "oauth_settings" add column "allow_registration" boolean not null default '1';
alter table "oauth_settings" add column "require_email_verified" boolean not null default '1';
alter table "oauth_settings" add column "use_pkce" boolean not null default '1';
alter table "oauth_settings" add column "clock_skew_seconds" smallint not null default '60';

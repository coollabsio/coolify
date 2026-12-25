alter table "server_settings" add column "is_logdrain_cloudwatch_enabled" boolean not null default '0';
alter table "server_settings" add column "logdrain_cloudwatch_region" varchar(255) null;
alter table "server_settings" add column "logdrain_cloudwatch_group" varchar(512) null;
alter table "server_settings" add column "logdrain_cloudwatch_stream_prefix" varchar(255) null;

alter table "server_settings" add column "is_traffic_analytics_enabled" boolean not null default '0';
alter table "server_settings" add column "geoip_maxmind_license_key" text null;
alter table "server_settings" add column "traffic_topn" integer not null default '50';
alter table "server_settings" add column "traffic_sample_threshold" integer not null default '0';
alter table "server_settings" add column "traffic_retention_1h_days" integer not null default '30';
alter table "server_settings" add column "traffic_retention_1d_days" integer not null default '395';
alter table "server_settings" add column "is_geoip_enabled" boolean not null default '1';
alter table "server_settings" add column "geoip_refresh_days" integer not null default '30';

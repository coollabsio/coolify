alter table "server_settings" add column "image_scan_syft_timeout" integer not null default '600';
alter table "server_settings" add column "image_scan_grype_timeout" integer not null default '600';
alter table "server_settings" add column "image_scan_cpus" decimal(5, 2) not null default '1';

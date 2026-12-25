alter table "server_settings" add column "log_archive_max_file_mb" integer not null default '10';
alter table "server_settings" add column "log_archive_max_total_mb" integer not null default '1024';
alter table "server_settings" add column "log_archive_retention_days" integer not null default '7';

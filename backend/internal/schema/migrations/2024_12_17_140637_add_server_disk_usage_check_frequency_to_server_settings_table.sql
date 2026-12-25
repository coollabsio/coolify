alter table "server_settings" add column "server_disk_usage_check_frequency" varchar(255) not null default '0 23 * * *';

alter table "application_settings" add column "is_gpu_enabled" boolean not null default '0';
alter table "application_settings" add column "gpu_driver" varchar(255) not null default 'nvidia';
alter table "application_settings" add column "gpu_count" varchar(255) null;
alter table "application_settings" add column "gpu_device_ids" varchar(255) null;
alter table "application_settings" add column "gpu_options" text null;

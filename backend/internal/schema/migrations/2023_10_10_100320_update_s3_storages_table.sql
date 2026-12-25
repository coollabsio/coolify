alter table "s3_storages" add column "is_usable" boolean not null default '0';
alter table "s3_storages" add column "unusable_email_sent" boolean not null default '0';

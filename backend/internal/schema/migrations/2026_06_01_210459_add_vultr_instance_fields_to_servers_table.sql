alter table "servers" add column if not exists "vultr_instance_id" varchar(255) null;
alter table "servers" add column if not exists "vultr_instance_status" varchar(255) null;

alter table "servers" add column "unreachable_email_sent" boolean not null default '0';
alter table "servers" drop column "unreachable_count";

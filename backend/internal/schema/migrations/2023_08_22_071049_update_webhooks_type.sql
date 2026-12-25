alter table "webhooks"
    alter column "type" type varchar(255),
    alter column "type" set not null,
    alter column "type" drop default,
    alter column "type" drop identity if exists;
comment on column "webhooks"."type" is NULL;
ALTER TABLE webhooks DROP CONSTRAINT webhooks_type_check;

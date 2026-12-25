alter table "applications"
    alter column "fqdn" type text,
    alter column "fqdn" drop not null,
    alter column "fqdn" drop default,
    alter column "fqdn" drop identity if exists;
comment on column "applications"."fqdn" is NULL;
alter table "application_previews"
    alter column "fqdn" type text,
    alter column "fqdn" drop not null,
    alter column "fqdn" drop default,
    alter column "fqdn" drop identity if exists;
comment on column "application_previews"."fqdn" is NULL;
alter table "service_applications"
    alter column "fqdn" type text,
    alter column "fqdn" drop not null,
    alter column "fqdn" drop default,
    alter column "fqdn" drop identity if exists;
comment on column "service_applications"."fqdn" is NULL;

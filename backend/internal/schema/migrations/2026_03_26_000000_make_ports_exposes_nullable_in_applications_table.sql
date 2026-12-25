alter table "applications"
    alter column "ports_exposes" type varchar(255),
    alter column "ports_exposes" drop not null,
    alter column "ports_exposes" drop default,
    alter column "ports_exposes" drop identity if exists;
comment on column "applications"."ports_exposes" is NULL;

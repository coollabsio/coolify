alter table "users"
    alter column "password" type varchar(255),
    alter column "password" drop not null,
    alter column "password" drop default,
    alter column "password" drop identity if exists;
comment on column "users"."password" is NULL;

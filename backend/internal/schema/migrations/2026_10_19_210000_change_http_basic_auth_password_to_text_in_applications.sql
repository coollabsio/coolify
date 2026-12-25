alter table "applications"
    alter column "http_basic_auth_password" type text,
    alter column "http_basic_auth_password" drop not null,
    alter column "http_basic_auth_password" drop default,
    alter column "http_basic_auth_password" drop identity if exists;
comment on column "applications"."http_basic_auth_password" is NULL;

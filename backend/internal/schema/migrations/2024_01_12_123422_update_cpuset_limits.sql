alter table "applications"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "applications"."limits_cpuset" is NULL;
alter table "standalone_postgresqls"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "standalone_postgresqls"."limits_cpuset" is NULL;
alter table "standalone_redis"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "standalone_redis"."limits_cpuset" is NULL;
alter table "standalone_mariadbs"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "standalone_mariadbs"."limits_cpuset" is NULL;
alter table "standalone_mysqls"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "standalone_mysqls"."limits_cpuset" is NULL;
alter table "standalone_mongodbs"
    alter column "limits_cpuset" type varchar(255),
    alter column "limits_cpuset" drop not null,
    alter column "limits_cpuset" drop default,
    alter column "limits_cpuset" drop identity if exists;
comment on column "standalone_mongodbs"."limits_cpuset" is NULL;
update "applications" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "applications"."deleted_at" is null;
update "standalone_postgresqls" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_postgresqls"."deleted_at" is null;
update "standalone_redis" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_redis"."deleted_at" is null;
update "standalone_mariadbs" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mariadbs"."deleted_at" is null;
update "standalone_mysqls" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mysqls"."deleted_at" is null;
update "standalone_mongodbs" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mongodbs"."deleted_at" is null;

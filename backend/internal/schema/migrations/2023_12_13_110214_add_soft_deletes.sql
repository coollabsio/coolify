alter table "applications" add column "deleted_at" timestamp(0) without time zone null;
alter table "standalone_postgresqls" add column "deleted_at" timestamp(0) without time zone null;
alter table "standalone_redis" add column "deleted_at" timestamp(0) without time zone null;
alter table "standalone_mongodbs" add column "deleted_at" timestamp(0) without time zone null;
alter table "standalone_mysqls" add column "deleted_at" timestamp(0) without time zone null;
alter table "standalone_mariadbs" add column "deleted_at" timestamp(0) without time zone null;
alter table "service_applications" add column "deleted_at" timestamp(0) without time zone null;
alter table "service_databases" add column "deleted_at" timestamp(0) without time zone null;

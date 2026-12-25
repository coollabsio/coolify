alter table "local_persistent_volumes" add column "standalone_sqlite_id" bigint null;
alter table "local_persistent_volumes" add constraint "local_persistent_volumes_standalone_sqlite_id_foreign" foreign key ("standalone_sqlite_id") references "standalone_sqlites" ("id") on delete set null;

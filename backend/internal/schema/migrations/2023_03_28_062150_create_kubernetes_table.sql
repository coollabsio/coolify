create table "kubernetes" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "kubernetes" add constraint "kubernetes_uuid_unique" unique ("uuid");

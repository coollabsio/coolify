create table "waitlists" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "type" varchar(255) not null,
    "email" varchar(255) not null,
    "verified" boolean not null default '0',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "waitlists" add constraint "waitlists_email_unique" unique ("email");

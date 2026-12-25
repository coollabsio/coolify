create table "team_invitations" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "team_id" bigint not null,
    "email" varchar(255) not null,
    "role" varchar(255) not null default 'member',
    "link" varchar(255) not null,
    "via" varchar(255) not null default 'link',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "team_invitations" add constraint "team_invitations_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "team_invitations" add constraint "team_invitations_team_id_email_unique" unique ("team_id", "email");
alter table "team_invitations" add constraint "team_invitations_uuid_unique" unique ("uuid");

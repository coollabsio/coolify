create table "teams" (
    "id" bigserial not null primary key,
    "name" varchar(255) not null,
    "description" varchar(255) null,
    "personal_team" boolean not null default '0',
    "smtp" json null,
    "smtp_notifications" json null,
    "discord" json null,
    "discord_notifications" json null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);

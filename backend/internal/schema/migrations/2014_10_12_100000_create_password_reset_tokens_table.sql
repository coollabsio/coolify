create table "password_reset_tokens" (
    "email" varchar(255) not null,
    "token" varchar(255) not null,
    "created_at" timestamp(0) without time zone null
);
alter table "password_reset_tokens" add primary key ("email");

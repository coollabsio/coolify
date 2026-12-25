create table "webhooks" (
    "id" bigserial not null primary key,
    "status" varchar(255) check ("status" in ('pending', 'success', 'failed')) not null default 'pending',
    "type" varchar(255) check ("type" in ('github', 'gitlab', 'bitbucket', 'lemonsqueezy')) not null,
    "payload" text not null,
    "failure_reason" text null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);

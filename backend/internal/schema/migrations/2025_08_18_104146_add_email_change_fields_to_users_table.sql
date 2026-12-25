alter table "users" add column "pending_email" varchar(255) null;
alter table "users" add column "email_change_code" varchar(6) null;
alter table "users" add column "email_change_code_expires_at" timestamp(0) without time zone null;

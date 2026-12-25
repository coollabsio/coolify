alter table "personal_access_tokens" add column if not exists "paused_at" timestamp(0) without time zone null;

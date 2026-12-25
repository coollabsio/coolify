alter table "users" add column "two_factor_secret" text null;
alter table "users" add column "two_factor_recovery_codes" text null;
alter table "users" add column "two_factor_confirmed_at" timestamp(0) without time zone null;

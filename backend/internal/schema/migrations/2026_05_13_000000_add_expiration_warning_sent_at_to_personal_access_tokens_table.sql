alter table "personal_access_tokens" add column "api_token_expiration_warning_sent_at" timestamp(0) without time zone null;
create index "personal_access_tokens_expiration_warning_index" on "personal_access_tokens" ("expires_at", "api_token_expiration_warning_sent_at");

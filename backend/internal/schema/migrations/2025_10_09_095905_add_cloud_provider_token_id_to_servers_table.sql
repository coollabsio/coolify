-- unless column servers.cloud_provider_token_id
alter table "servers" add column if not exists "cloud_provider_token_id" bigint null;
alter table "servers" add constraint "servers_cloud_provider_token_id_foreign" foreign key ("cloud_provider_token_id") references "cloud_provider_tokens" ("id") on delete set null;
-- end

alter table "server_settings" add column "cloudflare_tunnel_id" varchar(255) null;
alter table "server_settings" add column "cloudflare_tunnel_account_id" varchar(255) null;
alter table "server_settings" add column "cloudflare_tunnel_integration_token_id" bigint null;
alter table "server_settings" add constraint "server_settings_cloudflare_tunnel_integration_token_id_foreign" foreign key ("cloudflare_tunnel_integration_token_id") references "integration_tokens" ("id") on delete set null;

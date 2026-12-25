alter table "server_settings" add column if not exists "traefik_certificate_resolver" varchar(255) null default 'letsencrypt';
-- go

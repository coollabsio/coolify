alter table "servers" add column if not exists "digitalocean_droplet_id" bigint null;
alter table "servers" add column if not exists "digitalocean_droplet_status" varchar(255) null;

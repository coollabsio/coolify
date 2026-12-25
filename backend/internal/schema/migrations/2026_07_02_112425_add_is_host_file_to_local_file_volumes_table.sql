alter table "local_file_volumes" add column if not exists "is_host_file" boolean not null default '0';

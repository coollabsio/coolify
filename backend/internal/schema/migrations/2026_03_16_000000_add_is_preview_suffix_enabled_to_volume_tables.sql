alter table "local_file_volumes" add column "is_preview_suffix_enabled" boolean not null default '1';
alter table "local_persistent_volumes" add column "is_preview_suffix_enabled" boolean not null default '1';

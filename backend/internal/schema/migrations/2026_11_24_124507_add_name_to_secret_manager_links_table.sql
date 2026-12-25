alter table "secret_manager_links" add column if not exists "name" varchar(255) not null default 'default';
alter table "secret_manager_links" drop constraint "secret_manager_links_resourceable_type_resourceable_id_unique";
alter table "secret_manager_links" add constraint "secret_manager_links_resourceable_type_resourceable_id_name_unique" unique ("resourceable_type", "resourceable_id", "name");

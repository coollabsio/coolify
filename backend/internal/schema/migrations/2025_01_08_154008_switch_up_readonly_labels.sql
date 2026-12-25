update "application_settings" set "is_container_label_readonly_enabled" = NOT is_container_label_readonly_enabled;
alter table "application_settings"
    alter column "is_container_label_readonly_enabled" type boolean,
    alter column "is_container_label_readonly_enabled" set not null,
    alter column "is_container_label_readonly_enabled" set default '1',
    alter column "is_container_label_readonly_enabled" drop identity if exists;
comment on column "application_settings"."is_container_label_readonly_enabled" is NULL;

create table "application_settings" (
    "id" bigserial not null primary key,
    "is_static" boolean not null default '0',
    "is_git_submodules_enabled" boolean not null default '1',
    "is_git_lfs_enabled" boolean not null default '1',
    "is_auto_deploy_enabled" boolean not null default '1',
    "is_force_https_enabled" boolean not null default '1',
    "is_debug_enabled" boolean not null default '0',
    "is_preview_deployments_enabled" boolean not null default '0',
    "application_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);

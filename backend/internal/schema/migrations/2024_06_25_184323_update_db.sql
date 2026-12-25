-- a failure undoes this file, as in PHP
alter table "applications" drop column "docker_compose_pr_location";
alter table "applications" drop column "docker_compose_pr";
alter table "applications" drop column "docker_compose_pr_raw";
alter table "subscriptions" drop column "lemon_subscription_id";
alter table "subscriptions" drop column "lemon_order_id";
alter table "subscriptions" drop column "lemon_product_id";
alter table "subscriptions" drop column "lemon_variant_id";
alter table "subscriptions" drop column "lemon_variant_name";
alter table "subscriptions" drop column "lemon_customer_id";
alter table "subscriptions" drop column "lemon_status";
alter table "subscriptions" drop column "lemon_renews_at";
alter table "subscriptions" drop column "lemon_update_payment_menthod_url";
alter table "subscriptions" drop column "lemon_trial_ends_at";
alter table "subscriptions" drop column "lemon_ends_at";
alter table "environment_variables" add column "uuid" varchar(255) null;
update "environment_variables" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24), "updated_at" = date_trunc('second', now());
alter table "environment_variables"
    alter column "uuid" type varchar(255),
    alter column "uuid" set not null,
    alter column "uuid" drop default,
    alter column "uuid" drop identity if exists;
comment on column "environment_variables"."uuid" is NULL;
alter table "server_settings"
    alter column "metrics_history_days" type integer,
    alter column "metrics_history_days" set not null,
    alter column "metrics_history_days" set default '7',
    alter column "metrics_history_days" drop identity if exists;
comment on column "server_settings"."metrics_history_days" is NULL;
update "server_settings" set "metrics_history_days" = 7;

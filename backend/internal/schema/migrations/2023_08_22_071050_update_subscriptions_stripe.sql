alter table "subscriptions" add column "stripe_invoice_paid" boolean not null default '0';
alter table "subscriptions" add column "stripe_subscription_id" varchar(255) null;
alter table "subscriptions" add column "stripe_customer_id" varchar(255) null;
alter table "subscriptions" add column "stripe_cancel_at_period_end" boolean not null default '0';
alter table "subscriptions"
    alter column "lemon_subscription_id" type varchar(255),
    alter column "lemon_subscription_id" drop not null,
    alter column "lemon_subscription_id" drop default,
    alter column "lemon_subscription_id" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_order_id" type varchar(255),
    alter column "lemon_order_id" drop not null,
    alter column "lemon_order_id" drop default,
    alter column "lemon_order_id" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_product_id" type varchar(255),
    alter column "lemon_product_id" drop not null,
    alter column "lemon_product_id" drop default,
    alter column "lemon_product_id" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_variant_id" type varchar(255),
    alter column "lemon_variant_id" drop not null,
    alter column "lemon_variant_id" drop default,
    alter column "lemon_variant_id" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_variant_name" type varchar(255),
    alter column "lemon_variant_name" drop not null,
    alter column "lemon_variant_name" drop default,
    alter column "lemon_variant_name" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_customer_id" type varchar(255),
    alter column "lemon_customer_id" drop not null,
    alter column "lemon_customer_id" drop default,
    alter column "lemon_customer_id" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_status" type varchar(255),
    alter column "lemon_status" drop not null,
    alter column "lemon_status" drop default,
    alter column "lemon_status" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_renews_at" type varchar(255),
    alter column "lemon_renews_at" drop not null,
    alter column "lemon_renews_at" drop default,
    alter column "lemon_renews_at" drop identity if exists;
alter table "subscriptions"
    alter column "lemon_update_payment_menthod_url" type varchar(255),
    alter column "lemon_update_payment_menthod_url" drop not null,
    alter column "lemon_update_payment_menthod_url" drop default,
    alter column "lemon_update_payment_menthod_url" drop identity if exists;
comment on column "subscriptions"."lemon_subscription_id" is NULL;
comment on column "subscriptions"."lemon_order_id" is NULL;
comment on column "subscriptions"."lemon_product_id" is NULL;
comment on column "subscriptions"."lemon_variant_id" is NULL;
comment on column "subscriptions"."lemon_variant_name" is NULL;
comment on column "subscriptions"."lemon_customer_id" is NULL;
comment on column "subscriptions"."lemon_status" is NULL;
comment on column "subscriptions"."lemon_renews_at" is NULL;
comment on column "subscriptions"."lemon_update_payment_menthod_url" is NULL;

create table "subscriptions" (
    "id" bigserial not null primary key,
    "lemon_subscription_id" varchar(255) not null,
    "lemon_order_id" varchar(255) not null,
    "lemon_product_id" varchar(255) not null,
    "lemon_variant_id" varchar(255) not null,
    "lemon_variant_name" varchar(255) not null,
    "lemon_customer_id" varchar(255) not null,
    "lemon_status" varchar(255) not null,
    "lemon_trial_ends_at" varchar(255) null,
    "lemon_renews_at" varchar(255) not null,
    "lemon_ends_at" varchar(255) null,
    "lemon_update_payment_menthod_url" varchar(255) not null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);

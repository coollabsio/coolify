alter table "subscriptions"
    alter column "stripe_comment" type text,
    alter column "stripe_comment" drop not null,
    alter column "stripe_comment" drop default,
    alter column "stripe_comment" drop identity if exists;
comment on column "subscriptions"."stripe_comment" is NULL;

-- PHP also refuses null here, which fails for a subscription without a comment. 2025_04_01_124212 allows null again.
alter table "subscriptions"
    alter column "stripe_comment" type text,
    alter column "stripe_comment" drop default,
    alter column "stripe_comment" drop identity if exists;
comment on column "subscriptions"."stripe_comment" is NULL;

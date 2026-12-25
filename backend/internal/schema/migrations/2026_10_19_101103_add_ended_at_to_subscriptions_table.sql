alter table "subscriptions" add column "ended_at" timestamp(0) without time zone null;
create index "subscriptions_ended_at_index" on "subscriptions" ("ended_at");
update "subscriptions" set "ended_at" = updated_at where "stripe_invoice_paid" = false and "stripe_past_due" = false;

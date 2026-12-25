alter table "subscriptions" add column "stripe_checkout_reminder_sent_at" timestamp(0) without time zone null;

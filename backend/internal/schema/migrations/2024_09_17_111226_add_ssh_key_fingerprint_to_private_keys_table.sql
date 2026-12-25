alter table "private_keys" add column "fingerprint" varchar(255) null;
-- PHP finds no fingerprint for the keys that exist: the migration before this one encrypted them.

alter table "audit_events" add column "level" varchar(16) not null default 'info';
create index "audit_events_level_index" on "audit_events" ("level");

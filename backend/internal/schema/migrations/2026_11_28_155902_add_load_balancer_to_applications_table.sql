alter table "applications" add column "load_balancer_strategy" varchar(255) not null default 'round_robin';
alter table "applications" add column "is_sticky_session_enabled" boolean not null default '0';
alter table "applications" add column "sticky_session_cookie_name" varchar(255) not null default 'lb';
alter table "applications" add column "sticky_session_max_age" integer null;

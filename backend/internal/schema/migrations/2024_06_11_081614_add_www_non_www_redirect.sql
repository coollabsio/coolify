alter table "applications" add column "redirect" varchar(255) check ("redirect" in ('www', 'non-www', 'both')) not null default 'both';

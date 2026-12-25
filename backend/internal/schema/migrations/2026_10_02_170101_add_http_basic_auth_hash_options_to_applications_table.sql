alter table "applications" add column "http_basic_auth_hash_algorithm" varchar(255) not null default 'bcrypt';
alter table "applications" add column "http_basic_auth_bcrypt_cost" smallint not null default '10';
alter table "applications" add column "http_basic_auth_argon2id_memory_cost" integer not null default '65536';
alter table "applications" add column "http_basic_auth_argon2id_time_cost" smallint not null default '4';

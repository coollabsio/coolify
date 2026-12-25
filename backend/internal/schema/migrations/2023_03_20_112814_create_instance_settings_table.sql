create table "instance_settings" (
    "id" bigserial not null primary key,
    "public_ipv4" varchar(255) null,
    "public_ipv6" varchar(255) null,
    "fqdn" varchar(255) null,
    "wildcard_domain" varchar(255) null,
    "default_redirect_404" varchar(255) null,
    "public_port_min" integer not null default '9000',
    "public_port_max" integer not null default '9100',
    "do_not_track" boolean not null default '0',
    "is_auto_update_enabled" boolean not null default '1',
    "is_registration_enabled" boolean not null default '1',
    "smtp" json null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);

alter table "team_invitations"
    alter column "link" type text,
    alter column "link" set not null,
    alter column "link" drop default,
    alter column "link" drop identity if exists;
comment on column "team_invitations"."link" is NULL;

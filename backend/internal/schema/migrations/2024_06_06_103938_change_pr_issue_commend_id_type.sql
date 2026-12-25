alter table "application_previews"
    alter column "pull_request_issue_comment_id" type varchar(255),
    alter column "pull_request_issue_comment_id" drop not null,
    alter column "pull_request_issue_comment_id" drop default,
    alter column "pull_request_issue_comment_id" drop identity if exists;
comment on column "application_previews"."pull_request_issue_comment_id" is NULL;

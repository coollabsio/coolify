-- if column server_settings.is_logdrain_highlight_enabled
-- go
alter table "server_settings"
    drop column "is_logdrain_highlight_enabled",
    drop column "logdrain_highlight_project_id";
-- end

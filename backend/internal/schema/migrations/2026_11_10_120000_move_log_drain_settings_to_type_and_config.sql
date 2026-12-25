alter table "server_settings" add column if not exists "logdrain_type" varchar(255) null;
alter table "server_settings" add column if not exists "logdrain_config" text null;
-- if column server_settings.is_logdrain_newrelic_enabled
-- go
alter table "server_settings"
    drop column "is_logdrain_newrelic_enabled",
    drop column "is_logdrain_axiom_enabled",
    drop column "is_logdrain_custom_enabled",
    drop column "is_logdrain_cloudwatch_enabled",
    drop column "logdrain_newrelic_license_key",
    drop column "logdrain_newrelic_base_uri",
    drop column "logdrain_axiom_api_key",
    drop column "logdrain_axiom_dataset_name",
    drop column "logdrain_axiom_domain",
    drop column "logdrain_custom_config",
    drop column "logdrain_custom_config_parser",
    drop column "logdrain_cloudwatch_region",
    drop column "logdrain_cloudwatch_group",
    drop column "logdrain_cloudwatch_stream_prefix";
-- end

update "applications" set "health_check_enabled" = false where "custom_healthcheck_found" = true and "health_check_enabled" = true;

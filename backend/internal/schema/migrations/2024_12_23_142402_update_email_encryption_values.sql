update "instance_settings" set "smtp_encryption" = case "smtp_encryption" when 'tls' then 'starttls' when 'ssl' then 'tls' else 'none' end
    where "smtp_encryption" in ('tls', 'ssl', '') or "smtp_encryption" is null;
update "email_notification_settings" set "smtp_encryption" = case "smtp_encryption" when 'tls' then 'starttls' when 'ssl' then 'tls' else 'none' end
    where "smtp_encryption" in ('tls', 'ssl', '') or "smtp_encryption" is null;

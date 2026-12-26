---
type: security
---
Protected the Mailpit page of the `Penpot` and `Penpot with S3` service templates with a generated username and password

- A new service shows them as `SERVICE_USER_MAILPIT` and `SERVICE_PASSWORD_MAILPIT` in its environment variables
- An existing service does not change: add `MP_UI_AUTH=${SERVICE_USER_MAILPIT}:${SERVICE_PASSWORD_MAILPIT}` to the `mailpit` service in its Compose file and restart it

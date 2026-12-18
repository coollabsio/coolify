---
type: added
---
Database backup schedules for the database containers of Git based Docker Compose applications ([#7528](https://github.com/coollabsio/coolify/issues/7528))

- Coolify finds the postgres, mysql, mariadb, and mongo containers of the Compose file and skips a backup while a deployment of the application runs. When the Compose file no longer has a database, or the database type changes, its schedules are disabled

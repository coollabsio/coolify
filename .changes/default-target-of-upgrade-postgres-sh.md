---
type: changed
---
Default target of `upgrade-postgres.sh` to PostgreSQL 19

- Checks the disk space, the image, and the row count of each table, and starts Coolify again with the old database when a step fails before the switch

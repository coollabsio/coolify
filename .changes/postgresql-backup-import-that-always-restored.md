---
type: fixed
---
PostgreSQL backup import that always restored into `POSTGRES_DB`, without a way to select another database ([#13048](https://github.com/coollabsio/coolify/issues/13048))

- `Import backup` has a `Restore into database` field and an option to create the database, and the confirmation shows the database that receives the backup
- The API and MCP accept `postgres_database` and `create_database`
- Replacing a database from an SQL backup keeps the owner of the database

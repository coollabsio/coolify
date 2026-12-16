---
type: added
---
Apache Cassandra as a standalone database

- Password authentication is on, and the admin user replaces the default `cassandra` superuser on the first start
- Scheduled backups take a `nodetool snapshot` and store the SSTables and the CQL schema of the selected keyspaces as one `.tar.gz` file, locally and on S3
- `Import Backup` restores such a backup: it drops the keyspaces of the backup, creates their schema again, and imports the data with `nodetool import`

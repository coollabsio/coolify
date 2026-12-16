---
type: added
---
Apache Cassandra as a standalone database

- Password authentication is on, and the admin user replaces the default `cassandra` superuser on the first start
- Scheduled backups take a `nodetool snapshot` and store the SSTables and the CQL schema of the selected keyspaces as one `.tar.gz` file, locally and on S3

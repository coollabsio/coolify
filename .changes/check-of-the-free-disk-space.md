---
type: added
version: 4.8.0-rc.2
---
Check of the free disk space on the database server before a database import

- The server needs two times the backup size and 1 GiB more, in `/tmp` and in the Docker data directory, for uploads, server paths, and S3 backups

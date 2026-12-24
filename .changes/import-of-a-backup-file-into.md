---
type: added
---
Import of a backup file into a cluster database from an upload or from an S3 storage, on the `Import Backup` page of the database

- The upload goes from Coolify to the server of the database through Flux. Coolify checks the file before the import and deletes it after the import or after 24 hours. ZIP, TAR, BZ2, and XZ files are not supported

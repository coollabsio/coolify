---
type: security
---
Limited the size of database backup uploads by the bytes that Coolify receives

- One user can upload up to 20 GiB of backup files in one hour, in the UI and through the API
- Backups that are uploaded on the `Import Backups` page and not imported within a day are deleted

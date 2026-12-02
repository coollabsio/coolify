---
type: security
---
Closed local database and storage backups, and uploaded files, to other users of the server

- Coolify sets each local backup directory to mode `700` at the next backup, which also protects the older backup files in it
- Database backups uploaded for a restore and files uploaded with the file browser are copied to the server with mode `600`

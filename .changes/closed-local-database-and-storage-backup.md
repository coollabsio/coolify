---
type: security
---
Closed local database and storage backups to other users of the server

- Coolify sets each local backup directory to mode `700` at the next backup, which also protects the older backup files in it

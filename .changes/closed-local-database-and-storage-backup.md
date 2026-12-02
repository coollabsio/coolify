---
type: security
---
Closed the Coolify data directory, local backups, and uploaded files on servers to other users of the server

- On servers with the root SSH user, Coolify sets `/data/coolify` to mode `700` once at the upgrade, and again when it validates the server, deploys an application, starts a database or service, or runs a local backup. The mode is not recursive, so the files and mounts in it keep their modes
- Coolify sets each local backup directory to mode `700` at the next backup, which also protects the older backup files in it
- Database backups uploaded for a restore and files uploaded with the file browser are copied to the server with mode `600`

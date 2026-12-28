---
type: added
---
SQLite as the database of a new installation with the image without PHP, `DB_CONNECTION=sqlite` for the install script

- PostgreSQL stays the default, and an installation cannot change its database later
- `Settings` > `Backup` backs up the SQLite file, and `coolify db:restore` restores a backup

---
type: changed
version: 4.8.0-rc.2
---
Replaced the hourly upload limit of database backups with a limit on the disk space that the uploads use

- The staged files and unfinished uploads of one team can use up to 20 GiB, and the space comes back when an import or a cleanup deletes them
- An upload starts only when its declared size fits the limits of the team and of the instance, and at least 10 % of the disk stays free
- An upload cannot send more bytes than its declared size

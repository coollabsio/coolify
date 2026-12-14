---
type: fixed
---
Failed restores of one MySQL or MariaDB service database with `Access denied for user '-p'` when the container has no application user ([#5706](https://github.com/coollabsio/coolify/issues/5706))

- The restore uses the root account when `MYSQL_USER` or `MARIADB_USER` is not set

---
type: added
---
SSL for cluster databases, with a CA for each cluster, the `SSL` and `SSL mode` settings of v4, and `SSL host names` on the `General` page and in the API

- PostgreSQL, MySQL, MariaDB, MongoDB, Redis, KeyDB, Dragonfly, and ClickHouse get the SSL options at their next deploy. Coolify renews a certificate 30 days before it expires and notifies the team; the database gets it at its next deploy
- Redis, KeyDB, and Dragonfly accept TLS on port 6380, and ClickHouse on port 9440 (native) and 8443 (HTTPS). The plain ports stay open
- Each application of a cluster with a CA gets the CA certificate at `/etc/ssl/certs/coolify-ca.crt` at its next deploy, the path that the connection URLs use. A file or a volume of the application at that path wins

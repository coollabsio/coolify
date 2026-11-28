---
type: added
---
SSL for cluster databases, with a CA for each cluster, the `SSL` and `SSL mode` settings of v4, and `SSL host names` on the `General` page and in the API

- PostgreSQL, MySQL, MariaDB, MongoDB, and Redis get the v4 SSL options at their next deploy. Coolify renews a certificate 30 days before it expires and notifies the team; the database gets it at its next deploy

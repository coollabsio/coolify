---
type: security
---
Improved the checks of databases

- Redis and KeyDB databases with a custom configuration use the Coolify password unless the configuration sets `requirepass` itself. A commented `requirepass` line does not count, so an app that connects without a password must use the password from the connection URL

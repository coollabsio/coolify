---
type: fixed
---
Locked password of started KeyDB and Dragonfly databases in the UI, although they use the saved password on each start

- Restart the database to apply a change. When the `REDIS_PASSWORD` variable or a `requirepass` directive sets the password, the field is disabled and the API refuses a new password

---
type: fixed
---
Server transfer that showed `running` for up to 24 hours, when Coolify restarted during the transfer

- After the restart, Coolify asks the target instance for the result. Without this, both instances could manage the server, and a new transfer did not start

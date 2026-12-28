---
type: security
---
Ended the other sign-ins of a user after a password change also with `SESSION_DRIVER=redis`

- Deleting a team or a user also ends the sessions in Redis
- When Redis fails, the change is saved and Coolify tries again to end the sessions
- A session from before a password change is rejected on its next request

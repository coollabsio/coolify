---
type: security
---
Locked manual webhook secrets shorter than 32 characters for each application after 30 failed deliveries, also for deliveries with the correct secret

- Generated secrets (40 characters) are never locked. To stop lockouts of an application, click `Generate` on its `Webhooks` page and set the new secret at the Git host

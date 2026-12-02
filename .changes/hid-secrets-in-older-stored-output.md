---
type: security
---
Hid secrets in older stored output on the `Deployment Logs` and `Backups` pages

- Output on the `Deployment Logs` page and database backup output on the `Backups` page is redacted when it is shown, not only when it is written, for secrets that are still configured

---
type: changed
breaking: true
version: 4.8.0-rc.1
---
Returned the `GET /api/v1/audit-events`, `GET /api/v1/vulnerabilities`, and backup executions API lists as plain arrays, with the total in the `X-Total-Count` header

- The `data`, `resources`, `executions`, and `pagination` wrappers are gone, and every list accepts `page` and `per_page`

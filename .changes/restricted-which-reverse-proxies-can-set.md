---
type: security
---
Restricted which reverse proxies can set the client IP for `Allowed IPs`, rate limits, and audit logs

- Coolify uses the `X-Forwarded-For` header only from proxies on its own Docker networks or on the host

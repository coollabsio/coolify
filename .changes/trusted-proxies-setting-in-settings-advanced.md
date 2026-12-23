---
type: added
version: 4.8.0-rc.2
---
`Trusted proxies` setting in `Settings` > `Advanced` to choose which reverse proxies can set the client IP

- It accepts IPs, CIDR ranges, and container names such as `coolify-proxy`. When it is empty, Coolify trusts the proxies on its own Docker networks and on the host

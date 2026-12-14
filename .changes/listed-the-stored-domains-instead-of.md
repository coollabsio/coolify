---
type: fixed
---
Used the stored domains instead of the label hosts when `Label management` is `Managed manually` ([#12741](https://github.com/coollabsio/coolify/issues/12741))

- The `Domains` page, its DNS check, the `Links` menu, the resource list, the search, the deployment success notification, the GitHub deployment URL, `COOLIFY_URL`, `COOLIFY_FQDN`, the domain conflict check, and the Traefik certificate list use the hosts of the Traefik `Host(...)` rules and the Caddy site addresses in the labels
- A managed DNS record stays while labels route its host
- A switch back to `Managed by Coolify` asks first when the labels route hosts that are not in the domains

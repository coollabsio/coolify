---
type: fixed
---
Unhealthy `Databasus` one-click service, so its domain got no routing and no certificate ([#12962](https://github.com/coollabsio/coolify/issues/12962))

- The health check uses the `databasus healthcheck` command of the image, because the image has no `wget`

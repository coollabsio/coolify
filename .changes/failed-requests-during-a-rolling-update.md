---
type: fixed
version: 4.8.0-rc.2
---
Failed requests during a rolling update with Traefik, for up to the stop grace period, when the proxy labels of the application changed

- With Traefik, on the first deploy that adds the retry labels, the old container stops at once, without the stop grace period, because Traefik does not route to the application while both containers run. Later deploys and Caddy stop the old container with the stop grace period
- Applications with labels from an older version show the `Retry failed requests on another container` recommendation on the `General` page, and `Update labels` adds the retry labels

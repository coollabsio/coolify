---
type: changed
---
Docker Compose applications to get `HOST` only when the Compose file or an environment variable sets it, like `PORT` ([#12902](https://github.com/coollabsio/coolify/issues/12902))

- Coolify no longer adds `HOST=0.0.0.0` to every service. A service that must listen on all interfaces and reads `HOST`, for example an Astro Node server, needs `HOST: 0.0.0.0` in its `environment`

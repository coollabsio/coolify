---
type: fixed
---
Slow forced stop of the `coolify` container, because Docker sent a stop signal that the container ignored ([#12995](https://github.com/coollabsio/coolify/issues/12995))

- The image now stops with `SIGTERM`, so `docker stop` shuts down all services gracefully

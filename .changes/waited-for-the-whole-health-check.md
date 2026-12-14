---
type: fixed
---
Waited for the whole health check start period before the first health check of a deployment, and failed slow-starting containers before Docker finished its retries ([#2332](https://github.com/coollabsio/coolify/issues/2332))

- The deployment checks the health from the start. Failed checks in the start period do not count, and a healthy container ends the start period

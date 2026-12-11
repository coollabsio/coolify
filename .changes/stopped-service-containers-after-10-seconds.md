---
type: fixed
---
Stopped service containers after 10 seconds on `Pull latest and restart`, `Force Restart`, and deploys, when the Compose file sets no `stop_grace_period` ([#12719](https://github.com/coollabsio/coolify/issues/12719))

- Each service without a `stop_grace_period` now gets 30 seconds. The first redeploy after the upgrade still uses the old 10 seconds, because Docker uses the value of the old container

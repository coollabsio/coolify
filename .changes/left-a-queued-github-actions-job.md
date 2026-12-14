---
type: fixed
---
Left a queued GitHub Actions job without a runner when jobs that Coolify already served took its runners ([#12724](https://github.com/coollabsio/coolify/issues/12724))

- The runner attempt limit applies only when a job unknown to Coolify takes the runner

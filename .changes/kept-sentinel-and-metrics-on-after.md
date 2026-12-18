---
type: fixed
version: 4.8.0-rc.2
---
Kept Sentinel and metrics on after a server changed to `Builds only` in `General` or through `PATCH /api/v1/servers/{uuid}` ([#12934](https://github.com/coollabsio/coolify/issues/12934))

- Coolify turns metrics and Sentinel off and removes the Sentinel container when a server becomes build only. On a build server that still has Sentinel on, `Disable Metrics` stops it

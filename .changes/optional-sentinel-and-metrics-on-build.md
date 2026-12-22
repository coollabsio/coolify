---
type: added
---
Optional Sentinel and metrics on build servers, with `Turn on Sentinel` on the `Sentinel` page of a build server and `is_build_server_sentinel_enabled` in `PATCH /api/v1/servers/{uuid}/sentinel` ([#13000](https://github.com/coollabsio/coolify/issues/13000))

- The default is off. A server that becomes build only keeps Sentinel when it is on for the server

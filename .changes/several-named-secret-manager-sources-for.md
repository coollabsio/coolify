---
type: added
version: 4.8.0-rc.1
---
Several named secret manager sources for one resource, referenced as `{{vault.<source>.KEY}}` in variables ([#12641](https://github.com/coollabsio/coolify/issues/12641))

- `{{vault.KEY}}` keeps reading the `default` source
- A deployment fails when a variable already had the form `{{vault.<source>.KEY}}` and the resource has no source with that name

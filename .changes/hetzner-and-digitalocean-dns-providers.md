---
type: added
version: 4.8.0-rc.2
---
Hetzner DNS and DigitalOcean DNS as DNS providers for integration tokens, with automatic DNS records for domains

- Add the token in `Security` > `Integration tokens`. Hetzner DNS needs a Hetzner Cloud API token with `Read & Write` permission, and the zones must be in primary mode in the Hetzner Console
- DigitalOcean DNS needs a personal access token with the `domain` read, create, update, and delete scopes. Coolify marks each record that it creates with a TXT record named `_coolify-<type>-<name>`

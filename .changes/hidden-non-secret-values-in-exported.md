---
type: fixed
version: 4.8.0-rc.2
---
Hidden non-secret values in exported logs, such as numeric IDs, IP addresses, `production`, and generated service URLs, when they matched an environment variable value ([#12926](https://github.com/coollabsio/coolify/issues/12926))

- A value stays hidden when its key looks sensitive, such as `BOT_TOKEN`, or when the variable is locked

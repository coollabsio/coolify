---
type: fixed
version: 4.8.0-rc.2
---
Hid `Runtime Logs` and the full deployment log from team admins on resources that `coolify.json` manages ([#12845](https://github.com/coollabsio/coolify/issues/12845))

- The read-only lock of `coolify.json` blocks changes only, not log access

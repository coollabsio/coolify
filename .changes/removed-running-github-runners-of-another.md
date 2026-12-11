---
type: fixed
---
Removed running GitHub runners of another server on the same host during runner reconciliation ([#12793](https://github.com/coollabsio/coolify/issues/12793))

- Only runner containers without a provisioning, idle, or running execution on any server are removed

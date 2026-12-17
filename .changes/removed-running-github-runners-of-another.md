---
type: fixed
---
Removed running GitHub runners of another Coolify instance on a shared build server ([#12933](https://github.com/coollabsio/coolify/issues/12933))

- Each runner container has a label with the uuid of its server, and the reconcile removes only orphaned runners of its own server. Runners started before this version are cleaned up as before

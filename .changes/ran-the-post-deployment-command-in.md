---
type: fixed
---
Ran the post-deployment command in the old container after a rolling update failed its health check ([#12947](https://github.com/coollabsio/coolify/issues/12947))

- The deployment now stops after the rollback and fails one time

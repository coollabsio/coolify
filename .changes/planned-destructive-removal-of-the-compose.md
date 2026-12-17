---
type: fixed
version: 4.8.0-rc.2
---
Planned destructive removal of the Compose volumes and file mounts of Docker Compose applications on each push to a `coolify.json` branch ([#12852](https://github.com/coollabsio/coolify/issues/12852))

- The Compose file owns these mounts, and `coolify.json` rejects `storages` and `files` for Docker Compose applications

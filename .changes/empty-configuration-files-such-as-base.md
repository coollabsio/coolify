---
type: fixed
---
Empty configuration files, such as `base-config.json` of SeaweedFS, in a cloned service when the source had no saved content for the file ([#12842](https://github.com/coollabsio/coolify/issues/12842))

- The clone and each start read the file from the server when Coolify has no saved content for it

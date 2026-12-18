---
type: added
version: 4.8.0-rc.2
---
Variables in the container path of Docker Compose volumes, such as `${DATA_DIR:-/app/data}` ([#12870](https://github.com/coollabsio/coolify/issues/12870))

- Coolify uses the value from the environment variables of the resource, else the default, and stores that path for the storage. A variable without a value or a default stops the deployment with an error that names it

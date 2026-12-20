---
type: security
version: 4.8.0-rc.1
---
Limited the environment variables of a Docker Compose application or service to the containers that you select ([#7655](https://github.com/coollabsio/coolify/issues/7655))

- Select them in the `Containers` setting of a variable. A variable without a selection still goes to all containers

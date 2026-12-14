---
type: fixed
---
Failed preview deployments when the Docker Compose file of the pull request has an `include` section

- The includes are read before the deployment removes the Git data of its checkout

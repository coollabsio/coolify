---
type: changed
version: 4.8.0-rc.1
---
The default of `Build secrets` for new applications to `Docker BuildKit secrets`, so that build-time values stay out of the image layers

- Existing applications keep their setting, and the deployment log warns when the Dockerfile does not work with build secrets

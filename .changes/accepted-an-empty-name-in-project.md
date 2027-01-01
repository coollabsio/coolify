---
type: fixed
---
Accepted an empty name in project and environment updates through the API ([#13120](https://github.com/coollabsio/coolify/issues/13120))

- An empty or null name gets a validation error and leaves the name unchanged; a request without a name still updates the description

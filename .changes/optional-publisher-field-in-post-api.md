---
type: added
prerelease: true
---
Optional `publisher` field in `POST /api/v1/auth/oidc/token`, so a publisher of another team with the same rules does not block a CI job

- The field takes the UUID of the publisher, which `Keys & Tokens` > `API Tokens` > `Trusted publishers` shows

---
type: added
version: 4.8.0-rc.2
---
Trusted publishers, so CI jobs exchange their OIDC ID token for a short-lived API token instead of storing a long-lived one

- Add a publisher in `Keys & Tokens` > `API Tokens` > `Trusted publishers` for GitHub Actions, GitLab CI, or another OIDC issuer. The CI job sends its ID token to `POST /api/v1/auth/oidc/token` and gets a token that expires after 15 minutes by default
- A CI job can send the UUID of its publisher in the `publisher` field, so a publisher of another team with the same rules does not block it. The page shows the UUID

---
type: security
---
Separated the token that servers use to clone from GitLab from the token that Coolify uses for the GitLab API

- The token on the servers can only read repositories, and the other token stays in Coolify
- New connections request `read_api` instead of `api` for the GitLab API
- For an existing connection, select `Approve in GitLab` on the page of the source. Deployments use the old token until then
- A failed GitLab connection shows its error message
- `Reconnect` on the page of a connected source replaces both tokens, for example after GitLab revoked them

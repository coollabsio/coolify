---
type: security
---
Limited the GitLab source connection to read-only access

- New connections request the `read_api` and `read_repository` scopes instead of `api`
- For an existing connection, enable these scopes on the OAuth application in GitLab, then select `Reconnect to GitLab` on the page of the source

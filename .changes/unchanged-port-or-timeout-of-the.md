---
type: fixed
---
Unchanged port and timeout of the running public proxy after an API update of `public_port` or `public_port_timeout`

- The proxy of a public database restarts with the new values, so this change needs a token with the `deploy` ability
- This applies to `PATCH /api/v1/databases/{uuid}` and `PATCH /api/v1/services/{uuid}/databases/{database_uuid}`

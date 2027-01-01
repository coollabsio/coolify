---
type: fixed
---
Unchanged port and timeout of the running public proxy after an API update of `public_port` or `public_port_timeout`

- The proxy of a public database restarts with the new values, so a token without the `deploy` ability gets `403`, as for `is_public`
- This applies to `PATCH /api/v1/databases/{uuid}` and `PATCH /api/v1/services/{uuid}/databases/{database_uuid}`

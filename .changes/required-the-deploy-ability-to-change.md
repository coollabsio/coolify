---
type: changed
breaking: true
---
Required the `deploy` ability to change `public_port` or `public_port_timeout` of a public database through the API

- Changing these fields restarts the public proxy, so a token without the `deploy` ability gets `403`
- This applies to `PATCH /api/v1/databases/{uuid}` and `PATCH /api/v1/services/{uuid}/databases/{database_uuid}`

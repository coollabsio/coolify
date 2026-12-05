---
type: fixed
---
Returned 403 instead of 404 when an API token cancelled a deployment of another team

- `POST /api/v1/deployments/{uuid}/cancel` returns 404 `Deployment not found.`, like the other deployment routes

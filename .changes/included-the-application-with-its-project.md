---
type: fixed
---
Included the application with its project, team, and server in the deployment responses of the API

- `GET /api/v1/deployments` and `GET /api/v1/deployments/{uuid}` return the deployment fields only. Use `application_id` or `GET /api/v1/applications/{uuid}` for the application
- Deployment responses contain only the documented deployment fields

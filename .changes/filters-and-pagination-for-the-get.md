---
type: added
version: 4.8.0-rc.1
---
Filters and pagination for the `GET /api/v1/applications`, `GET /api/v1/databases`, and `GET /api/v1/services` API endpoints ([#5567](https://github.com/coollabsio/coolify/issues/5567))

- Filter by `project_uuid`, `environment_uuid`, `server_uuid`, `status`, and `name`, and applications also by `tag`
- With `page` and `per_page`, the response is paginated and `X-Total-Count` gives the total. The deployments, previews, executions, and vulnerabilities lists accept them too
- The `skip` and `take` parameters of the deployments list still work, but are deprecated

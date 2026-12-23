---
type: changed
version: 4.8.0-rc.2
---
Management of the endpoint URLs of Garage, MinIO and Logto on the `Domains` page instead of in their environment variables

- Each domain has an `Endpoint` that sets its internal port, and Coolify writes the first domain of each endpoint to its environment variable
- A change of an endpoint variable, for example through the API, replaces the first domain of its endpoint
- Services on the legacy Compose parser, and containers without all endpoint variables of their image, keep their URLs in environment variables and show no `Endpoint`

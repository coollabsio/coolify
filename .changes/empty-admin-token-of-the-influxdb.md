---
type: fixed
---
Ignored login settings in the `InfluxDB` service template, and an empty session secret in the `NewAPI` service template

- `InfluxDB`: a new service creates the user, organization, bucket, and admin token that Coolify shows. Before, InfluxDB ignored these values and showed its setup page
- `InfluxDB`: an existing service that adopts the new template keeps its data, login, and tokens. InfluxDB does not use the new values that Coolify shows. If you did not finish the setup page, finish it or create a new service
- `NewAPI`: users stay logged in after a restart of the container. An existing service that adopts the new template logs out all users one last time

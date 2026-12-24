---
type: added
---
An `Environment access` setting for secret manager tokens, to limit them to selected environments
- A token without access to an environment is not offered there, and deployments that use it there fail
- A resource cannot move to an environment that its secret manager tokens do not allow
- The REST API and the MCP server set it with `environment_uuids`
- A server transfer keeps the setting, and needs a target instance that supports it

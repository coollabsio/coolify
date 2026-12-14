---
type: fixed
---
Read only the first container in the MCP `get_logs` tool for Docker Compose applications ([#12855](https://github.com/coollabsio/coolify/issues/12855))

- `get_logs` takes a `service_name` argument. Without it, an application with more than one compose service returns the service names to pick from

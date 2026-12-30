---
type: fixed
---
Kept the placeholder IP address of a cloud server after the team paid its subscription again

- Coolify restores the previous IP address and checks the server
- `Restore previous IP` on the server page, `POST /servers/{uuid}/previous-ip/restore`, and the `restore_previous_ip` action of the `manage_server` MCP tool do the same on request

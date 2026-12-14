---
type: fixed
---
MCP `get_logs` refused to read the logs of restarting or exited containers ([#12848](https://github.com/coollabsio/coolify/issues/12848))

- It reads any container that exists on the server and returns `no_container` only when there is none

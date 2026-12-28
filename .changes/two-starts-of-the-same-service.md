---
type: fixed
---
Two starts of the same service at the same time through the MCP server of the image without PHP

- The MCP server reserves the service and writes its files before it answers, as the API does, so it also reports a start that fails
- The stop of a stopped database or service answers that it is stopped already, and queues nothing

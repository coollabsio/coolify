---
type: added
---
Optional `since` and `until` time range for the MCP `get_logs` tool and the logs endpoints of the API, so logs before a crash can be read ([#12961](https://github.com/coollabsio/coolify/issues/12961))

- `get_logs` also returns `truncated`, `first_timestamp`, and `last_timestamp`. When `truncated` is true, call it again with `until` set to `first_timestamp` to read older lines

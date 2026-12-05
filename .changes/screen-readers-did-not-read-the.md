---
type: fixed
---
Screen readers did not read the name field of a delete confirmation, the result of each step in `Validate connection` of a server, or the title of a process dialog after the page updated

- The name field has a label, and each validation step names its status: done, failed, in progress, or waiting
- Process dialogs, such as `Validate and configure` and `Proxy Startup Logs`, keep their name when the page updates

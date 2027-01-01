---
type: security
---
Required the `deploy` ability to turn on image scanning of a server and to transfer a server through the API

- The MCP tool `manage_image_scanning` needs the same ability to turn on scanning of a server
- `write` is still enough to turn scanning off and to change the scanner limits
- `Transfer back` needs a token with `root`, or with `read:sensitive`, `write`, and `deploy`, from the instance that manages the server

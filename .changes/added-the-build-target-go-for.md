---
type: maintenance
---
Added the build target `go` for a Coolify image without PHP and Node, which is not published

- It serves only the Svelte interface. `backend/README.md` tells how to build and test it
- `COOLIFY_HEADLESS=true` runs it without web pages: only the API, MCP, the webhooks, and the jobs. `coolify api:token` creates the first API token

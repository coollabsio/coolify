---
type: fixed
---
Failing deployments on a build server or on several servers without a Docker image name in the image without PHP

- The pages, the API and the MCP server refuse the deployment, restart or rollback before the build and ask for the Docker image name
- A webhook stores the deployment as failed with the same reason

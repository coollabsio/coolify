---
type: fixed
---
Mounting of a server directory into the container for a Compose volume with only a container path

- A volume such as `/data` is an anonymous volume, as in Docker Compose
- An existing resource keeps the mounted directory and shows a warning in the deployment log, until you delete its entry in `Persistent Storage` and redeploy

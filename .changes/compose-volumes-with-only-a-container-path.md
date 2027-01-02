---
type: changed
---
Compose volumes with only a container path, which are now anonymous volumes in new applications and services

- A volume such as `/data` is an anonymous volume, as in Docker Compose, and does not mount the same directory of the server
- An anonymous volume is empty again after a redeploy of an application, or a stop of a service. To keep the data, use a named volume such as `app-data:/data`
- Existing applications and services keep their mounts
- A clone of an existing application or service is new, so it gets an anonymous volume
- To mount the Docker socket of the server, use `/var/run/docker.sock:/var/run/docker.sock` in the Compose file. The deployment log shows a warning for `/var/run/docker.sock` without a host path

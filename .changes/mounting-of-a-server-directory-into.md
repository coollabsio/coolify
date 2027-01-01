---
type: fixed
---
Mounting of a server directory into the container for a Compose volume with only a container path

- In new applications and services, a volume such as `/data` is an anonymous volume, as in Docker Compose
- Existing applications and services keep their mounts
- A clone of an existing application or service is new, so it gets an anonymous volume
- To mount the Docker socket of the server, use `/var/run/docker.sock:/var/run/docker.sock` in the Compose file

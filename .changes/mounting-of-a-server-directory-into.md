---
type: fixed
---
Mounting of a server directory into the container for a Compose volume with only a container path

- In new applications and services, a volume such as `/data` is an anonymous volume, as in Docker Compose
- An anonymous volume is empty again after a redeploy of an application, or a stop of a service. To keep the data, use a named volume such as `app-data:/data`
- Existing applications and services keep their mounts
- A clone of an existing application or service is new, so it gets an anonymous volume
- To mount the Docker socket of the server, use `/var/run/docker.sock:/var/run/docker.sock` in the Compose file

---
type: fixed
---
Mounting of a server directory into the container for a Compose volume with only a container path

- A volume such as `/data` is an anonymous volume, as in Docker Compose
- If the mount has an entry in `Persistent Storage`, Coolify keeps the server directory mounted and logs a deployment warning until you delete the entry and redeploy
- Without a saved entry, a path such as `/tmp` or `/var/run/docker.sock` becomes an anonymous volume without a warning on the first deployment after the upgrade
- If the container needs the server’s Docker socket, use `/var/run/docker.sock:/var/run/docker.sock` in the Compose file

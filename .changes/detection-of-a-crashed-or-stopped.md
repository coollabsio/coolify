---
type: changed
---
Detection of a crashed or stopped container on cluster servers, which now takes under 1 second instead of up to 15 seconds

- Sentinel reads the Podman events of the server and checks the containers again at each change
- A crashed container restarts with the same backoff as before
- The server page shows a warning when Podman events are not available

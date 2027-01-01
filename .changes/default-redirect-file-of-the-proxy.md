---
type: fixed
---
Default redirect file of the proxy for the wrong Traefik version after a server transfer, until the next version check

- The detected Traefik version moves with the server. Without it, Traefik 2 answered `404` instead of `503` for stopped resources, and Traefik 3.4 and newer answered `400` instead of `404` to requests such as `PUT` and `DELETE` for unknown domains

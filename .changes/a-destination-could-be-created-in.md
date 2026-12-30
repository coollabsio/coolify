---
type: fixed
---
New destinations in the UI that used a reserved or existing Docker network

- `Destinations` refuses `bridge`, `host`, `none`, and a network that exists on the server. `Scan networks` still adds an existing network

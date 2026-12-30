---
type: fixed
---
Cloudflare Tunnel that stayed on the server and at Cloudflare after it was disabled through the API

- Disabling removes the `cloudflared` container, the managed DNS records, and the tunnel. It needs a token with the `deploy` ability
- The response lists the parts that Coolify could not remove in `warnings`, also the `cloudflared` container when the server does not respond. The UI shows the same warning

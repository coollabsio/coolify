---
type: fixed
---
Kept cloud servers at Hetzner, DigitalOcean, and Vultr when the cloud token was deleted right after the server ([#12752](https://github.com/coollabsio/coolify/issues/12752))

- A cloud token cannot be deleted while a delete of one of its servers still waits, and a failed Hetzner delete without a token sends a notification

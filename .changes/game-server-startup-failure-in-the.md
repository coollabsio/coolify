---
type: fixed
---
Game server startup failure in the Wings and Pterodactyl with Wings templates ([#12971](https://github.com/coollabsio/coolify/issues/12971))

- For existing services, add `/run/wings:/run/wings` to the Wings volumes and redeploy

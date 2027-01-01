---
type: added
---
DNS failover for the domains of cluster applications

- When an ingress server is offline, Coolify removes its DNS records while another ingress server is online, and adds them again when it is back
- Only zones with automatic DNS on are changed

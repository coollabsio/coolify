---
type: added
---
`Move to cluster` for v4 applications, databases, and services, with `Move back` for 7 days

- Coolify copies the volumes while the resource runs, stops it, copies them again, deploys the cluster resource, and moves the domains. The API has `POST /applications/{uuid}/move-to-cluster`, `POST /databases/{uuid}/move-to-cluster`, `POST /services/{uuid}/move-to-cluster`, `GET /cluster-moves/{uuid}`, and `POST /cluster-moves/{uuid}/move-back`
- A Docker Compose application or a one-click service becomes a cluster stack on one server and keeps its variables, such as passwords. A resource with Compose keys that Nodes cannot run, such as `privileged`, `network_mode`, or `pid`, cannot move
- Coolify copies the certificate of each HTTPS domain from the Traefik or Caddy proxy of the v4 server to the cluster, so the cluster serves HTTPS before DNS changes. The move log shows the date by which DNS must point to the cluster
- A managed DNS record whose token has `Automatic DNS` off stays unchanged, so the domain works until you change it
- The Traefik or Caddy proxy of the v4 server forwards the moved domains to the ingress servers of the cluster, so clients with an old DNS answer reach the cluster. The forward ends at `Move back`, when the v4 resource is deleted, or when every domain resolves only to the ingress servers, at the earliest 24 hours after the move, or at `Stop forwarding`
- The check list of `Move to cluster` and the `DNS records` table of the `Domains` page of a cluster application show the DNS status of each domain: `Automatic`, `Automatic DNS off`, not connected for a domain at Cloudflare, Hetzner DNS, or DigitalOcean DNS without a token of the team (with a link to the DNS settings of the team), or `Manual` with the A or AAAA records to create for each ingress server
- The confirmation of `Move to cluster` lists the domains whose DNS records you must change after the move
- While the proxy of the v4 server still forwards the domains, Coolify keeps the stopped v4 resource after the 7 days, up to 30 days after the move, or until you click `Stop forwarding`. The team gets a notification when the delete waits, 2 days before the delete, and 14 days before the copied certificates expire

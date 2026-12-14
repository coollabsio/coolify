---
type: added
---
`Move to cluster` for v4 applications, databases, and services, with `Move back` for 7 days

- Coolify copies the volumes while the resource runs, stops it, copies them again, deploys the cluster resource, and moves the domains. The API has `POST /applications/{uuid}/move-to-cluster`, `POST /databases/{uuid}/move-to-cluster`, `POST /services/{uuid}/move-to-cluster`, `GET /cluster-moves/{uuid}`, and `POST /cluster-moves/{uuid}/move-back`
- A Docker Compose application or a one-click service becomes a cluster stack on one server and keeps its variables, such as passwords. A resource with Compose keys that Nodes cannot run, such as `privileged`, `network_mode`, or `pid`, cannot move

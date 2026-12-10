---
type: added
---
`Move to cluster` for v4 applications and databases, with `Move back` for 7 days

- Coolify copies the volumes while the resource runs, stops it, copies them again, deploys the cluster resource, and moves the domains. The API has `POST /applications/{uuid}/move-to-cluster`, `POST /databases/{uuid}/move-to-cluster`, `GET /cluster-moves/{uuid}`, and `POST /cluster-moves/{uuid}/move-back`

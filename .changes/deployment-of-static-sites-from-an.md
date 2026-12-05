---
type: added
order: 4
version: 4.8.0-rc.1
---
Deployment of static sites from an uploaded `.tar`, `.tar.gz`, or `.tgz` archive, with the `Static Site (Upload)` resource type and the API

- Each upload on the `General` page or through the API builds and deploys a new version
- `Redeploy`, `Restart`, and `Rollback` reuse the image on the server, because Coolify keeps no copy of the archive

---
type: security
---
Improved the checks of preview deployments

- Previews of Dockerfile, Nixpacks, Railpack, and static applications mount their own `-pr-<number>` copy of each storage. To share a storage with the application, set `PR suffix` to `Share volume`, or `PR deployment suffix` to `Share path` for a file storage

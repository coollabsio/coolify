---
type: changed
---
Added the volumes and file mounts of a cluster stack service to the Compose file of the stack, when you add them on the `Persistent Storage` page of the service

- Removing or editing such a volume or file also changes the Compose file. The `Files` tab also lists the `content:` files of the Compose file
- A stack from Git shows no add button, because its volumes and files come from the file in the repository

---
type: fixed
---
Slow `Load compose` and saves of the Compose file location for large repositories, because Coolify downloaded the content of every file

- Coolify now downloads only the Compose file, and all files only when the Compose file has an `include` section
- `Save` on the `General` page of a Compose application reads the Compose file from the repository only when `Base Directory` or `Docker Compose Location` changes. Use `Reload Compose` to get new content

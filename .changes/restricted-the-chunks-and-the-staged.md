---
type: security
version: 4.8.0-rc.2
---
Restricted the chunks and the staged files of database backup uploads

- Uploads accept DropZone chunks or one file, in the UI and through the API
- Through the API, the chunks of an upload are joined only by its `upload_id`
- The API keeps the 3 newest staged uploads of a team

---
type: fixed
version: 4.8.0-rc.2
---
Ignored size limit of database import uploads

- The upload of a database import stops at the first chunk when the declared file size is above 10 GiB, in the UI and through the API

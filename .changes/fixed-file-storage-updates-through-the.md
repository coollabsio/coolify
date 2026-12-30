---
type: fixed
---
File storage updates through the API that skipped the checks of the UI

- The API refuses new content for a host file, a directory, and a file that is too large, and refuses an invalid mount path

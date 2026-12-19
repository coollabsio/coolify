---
type: fixed
---
Showed a database or service as exited when the stop command failed on the server

- The status stays, and the stop reports the error. A container that was never created still counts as stopped. When the containers stop but their removal fails, the status is exited, and the stop reports the error

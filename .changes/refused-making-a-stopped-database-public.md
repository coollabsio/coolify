---
type: fixed
---
Public access of databases that the API changed without the checks of the UI

- The API refuses to make a stopped database public, also a database of a service, refuses a public port that another database uses, and restarts the proxy after a change of the public port or its timeout

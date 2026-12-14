---
type: fixed
---
Returned a server error instead of not found when a private key or cloud provider token was selected with an ID that is not a number

- The deploy key step of a new application and the `Private Key` and `Cloud Provider Token` selections of a server handle such a value like an unknown ID

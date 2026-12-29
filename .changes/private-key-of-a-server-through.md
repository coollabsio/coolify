---
type: changed
---
Private key of a server through `PATCH /api/v1/servers/{uuid}` in the image without PHP, to test the connection first

- A key that cannot connect gives a `422` and the server keeps its key
- A request that also changes the address or the port saves both and starts a validation

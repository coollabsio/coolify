---
type: fixed
---
Rejected API updates of a public database without a public port, also when the update did not change public access

- The API checks the public port only when a request changes `is_public` or `public_port`

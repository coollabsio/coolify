---
type: fixed
---
Lost address of the other instance and lost DNS records for `Enable management`, when `POST /api/v1/servers/{uuid}/transfer/complete` was called again without an address

- A second call keeps the saved address, the time of the transfer and the DNS records. A new valid address still replaces the old one

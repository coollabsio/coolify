---
type: added
---
Replicas of cluster applications without volumes on the `Servers` page and in the API, one replica on each server

- A deploy updates one replica at a time and stops at the first replica that does not get healthy. When a server goes offline, the other replicas keep serving, and automatic failover starts the lost replica on a free server

---
type: added
---
Replicas of cluster applications and stack services without volumes on the `Servers` page and in the API, one replica on each server

- A deploy updates one replica at a time and stops at the first replica that does not get healthy. When a server goes offline, the other replicas keep serving, and automatic failover starts the lost replica on a free server
- The `deploy.replicas` of a stack Compose file sets the replicas of its service. A value saved on the `Servers` page stays until the file changes `deploy.replicas`
- The `Servers` page and the API select the servers for the replicas. Scaling, `Move`, and automatic failover use only the selected servers

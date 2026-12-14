---
type: added
---
Replicas of cluster applications and stack services without volumes on the `Servers` page and in the API, spread over the servers first, then more than one on a server

- A deploy updates one replica at a time and stops at the first replica that does not get healthy. When a server goes offline, the other replicas keep serving, and automatic failover starts the lost replicas on the other servers
- The `deploy.replicas` of a stack Compose file sets the replicas of its service. A value saved on the `Servers` page stays until the file changes `deploy.replicas`
- The `Servers` page and the API select the servers for the replicas. Scaling, `Move`, and automatic failover use only the selected servers. One selected server is enough
- A server runs a second replica only when each allowed server runs one, so a process that uses one CPU, such as Node.js, can use more CPUs of a server. `Logs` and `Metrics` show each replica, named `#2` and up on a server with more than one

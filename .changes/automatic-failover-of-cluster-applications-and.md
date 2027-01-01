---
type: added
---
Automatic failover of cluster applications and stack services without volume data, when their cluster server stays offline

- The `Failover` setting is on the `Servers` page of a cluster application and on the `Configuration` page of a cluster stack, and the `Failover delay` and the pause are in the `Advanced` settings of the cluster. Coolify moves nothing while another server of the cluster still reaches the offline server, and databases and resources with volume data wait until the server comes back

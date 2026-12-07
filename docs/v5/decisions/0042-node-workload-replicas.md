# Decision 0042: Run more than one replica of a workload

**Status: Accepted, not built**

**Date: 2026-12-07**

## Context

A cluster workload runs one container on one Node. A cluster gives placement,
moves, and failover (decision 0039), but no scaling, and a Node failure stops
the workload until the failover moves it.

Most parts for replicas exist:

- `node_workload_nodes` already links a workload to many Nodes, one row for
  each Node, with two container slots for each row (decision 0022).
- Ingress and internal DNS route to every healthy endpoint that Sentinel
  publishes in Corrosion. Caddy already balances over several upstreams with a
  passive health check.
- `placementNode()` selects an allowed Node by role, network, CPU
  architecture, capacity, and access grants.

## Decision

- **Field.** A workload gets `replicas` (default 1). The application page and
  the API (decision 0029) show it. A stack service reads it from
  `deploy.replicas` of the Compose file.
- **One replica on each Node.** A replica is a row of `node_workload_nodes`.
  The number of replicas is at most the number of allowed Nodes. The user can
  select the Nodes, or Coolify adds the least loaded allowed Nodes.
- **Only without volume data.** A workload with a writable volume, every
  database, a service that shares a stack volume (decision 0024), and a
  preview keep 1 replica. Decision 0007 keeps each volume on one Node, and two
  writers on one volume are not allowed.
- **Deploy.** A deploy updates one replica at a time with the rolling deploy
  of decision 0022. When a replica does not get healthy, the deploy stops. The
  replicas that are not updated keep the old revision, and the operation
  reports the mixed state.
- **Scale.** A change of `replicas` needs no build. A new replica deploys the
  current revision on its Node after the network revision is applied. A
  removed replica drains first, then Coolify removes it.
- **Traffic.** Ingress and internal DNS send traffic to all healthy replicas.
  There are no sticky sessions.
- **Failover.** When a Node with a replica goes offline, the other replicas
  keep serving. With `automatic` failover (decision 0039), Coolify starts the
  replica on an allowed Node that does not run one. When no such Node exists,
  the workload runs with fewer replicas, and the team gets a notification.
- **One replica for each command.** A scheduled task and a pre- or
  post-deployment command run on one healthy replica. Logs and the terminal
  have a replica selector.
- **Published ports.** A workload with a published port (decisions 0016 and
  0037) keeps 1 replica in the first step.

## Consequences

- A workload without volume data can serve while one Node is down.
- A cluster with N Nodes runs at most N replicas of a workload.
- Each replica uses the memory and CPU of the workload, and two times that
  during its rolling deploy.
- Applications that keep sessions in memory must store them elsewhere before
  they use more than one replica.

## Not decided here

- More than one replica on one Node. It needs a new key for
  `node_workload_nodes`.
- Published ports with more than one replica.
- Autoscaling.
- Shared or replicated volumes (roadmap P5).

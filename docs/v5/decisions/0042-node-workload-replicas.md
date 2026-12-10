# Decision 0042: Run more than one replica of a workload

**Status: Accepted, built for cluster applications (2026-12-10)**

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

## Implementation (2026-12-10)

| # | Work | State |
| --- | --- | --- |
| 1 | Migration `2026_12_10_160525_add_replicas_to_node_workloads_table`: `node_workloads.replicas`, default 1 | Done |
| 2 | `NodeWorkload::replicasBlockedReason()`: a database, a preview, a stack service, an application with a volume, or with a published port keeps 1 replica. Adding a volume or a published port to an application with more than 1 replica is refused. | Done |
| 3 | **Replicas** on the **Servers** page of a cluster application, and `replicas` in `PATCH /api/v1/cluster-applications/{uuid}` and in the response. A change needs `update` and `deploy`. | Done |
| 4 | Scale (`ScaleNodeWorkload`): a new replica goes to `placementNode()` (least loaded allowed Node, access grants of the user) without the Nodes that run one, and deploys the deployed revision. `DispatchWorkloadDeployment::prepare()` assigns its address and waits for the network revision. A removed replica (offline Nodes first, then the newest) is removed by `RemoveNodeWorkloadReplicaJob`: `remove` with the drain, then the detach, the set sync, and a network revision. More than 1 replica needs `workload.reconcile.v1` and `workload.rolling_deploy.v1` on each Node, so the reconciler of the command path never rolls a stopped rollout forward. | Done |
| 5 | Rolling deploy (`RollOutNodeWorkload`): a deploy, a build, a rollback, and the deploy API create the deployment of the first Node only, with the other Nodes in `request.rollout_node_ids`. `TransitionOperation` starts the next Node when it succeeded. Any other end stops the rollout: the error ends with "The deploy stopped here. The replicas on *Nodes* keep the previous version." A newer queued deploy replaces the rest of a rollout. All deployments have one notification group: one notification, and the pre- and post-deployment commands run one time. | Done |
| 6 | Failover: `FailOverNode::target()` leaves out every Node that runs the workload. When no Node is free, the failover notification says "It runs with *n* of *m* replicas until a server is free." | Done |
| 7 | Ingress: Caddy used the `first` policy with the local endpoints first, so each ingress Node sent all requests to its local replica. Sentinel `c408409` (Rust and Go) uses `round_robin`. | Committed in Sentinel, not released |
| 8 | Logs, terminal, scheduled tasks | Nothing to do: logs show one block per server, the terminal lists the containers of every server, and a scheduled task runs in the first running container |
| 9 | Server transfer | Nothing to do: Node models are not transferred |

Checked on dev cluster 1 (Nodes `node-1` and `node-2`, Sentinel 1.1.11) with a `traefik/whoami` application:

- Scale 1 to 2: the new replica deployed on the other Node, and each ingress Node served its local replica.
- Redeploy with 2 replicas: Node 1, then Node 2 after Node 1 succeeded; one notification. 334 requests through both ingress Nodes during the deploy, all 200.
- A deploy of a tag that does not exist: it failed on Node 1, Node 2 got no deployment and kept serving, and the error named Node 2. 308 requests, all 200.
- Scale 2 to 1 (also through the API): the replica on Node 2 drained and was removed. Ingress on Node 2 sent requests to Node 1 two seconds later. 506 requests, all 200.
- A request for 3 replicas on 2 Nodes is refused, and nothing changes.
- The failover target with both Nodes in use: no target (before, it chose the other Node, which already ran the workload).

Not checked live: a failover that starts a replica on a free Node (needs a third Node and a power-off), the round-robin ingress (needs a Sentinel build on the Nodes), the refusal for a database and a stack service (the dev instance has none).

Not built:

- `deploy.replicas` of a stack service. A stack service keeps 1 replica.
- The selection of the Nodes by the user. Coolify adds the least loaded allowed Nodes, and **Move** changes the Node of a replica.

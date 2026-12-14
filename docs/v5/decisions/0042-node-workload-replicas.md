# Decision 0042: Run more than one replica of a workload

**Status: Accepted, built (2026-12-10, stacks, server selection, and more than one replica on a Node 2026-12-14)**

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
- **One replica on each Node** (changed on 2026-12-14: see "More than one replica on one Node"). A replica is a row of `node_workload_nodes`.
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
  Sticky sessions are an option (decision 0051).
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

- More than one replica on one Node: decided on 2026-12-14, see the section
  below.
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
| 7 | Ingress: Caddy used the `first` policy with the local endpoints first, so each ingress Node sent all requests to its local replica. Sentinel `c408409` (Rust and Go) uses `round_robin`. | On Sentinel `main`, not released. The dev Nodes run a Go build with it |
| 8 | Logs, terminal, scheduled tasks | Nothing to do: logs show one block per server, the terminal lists the containers of every server, and a scheduled task runs in the first running container |
| 9 | Server transfer | Nothing to do: Node models are not transferred |

Checked on dev cluster 1 (Nodes `node-1` and `node-2`, Sentinel 1.1.11) with a `traefik/whoami` application:

- Scale 1 to 2: the new replica deployed on the other Node, and each ingress Node served its local replica.
- Redeploy with 2 replicas: Node 1, then Node 2 after Node 1 succeeded; one notification. 334 requests through both ingress Nodes during the deploy, all 200.
- A deploy of a tag that does not exist: it failed on Node 1, Node 2 got no deployment and kept serving, and the error named Node 2. 308 requests, all 200.
- Scale 2 to 1 (also through the API): the replica on Node 2 drained and was removed. Ingress on Node 2 sent requests to Node 1 two seconds later. 506 requests, all 200.
- A request for 3 replicas on 2 Nodes is refused, and nothing changes.
- The failover target with both Nodes in use: no target (before, it chose the other Node, which already ran the workload).

Not checked live on 2026-12-10: a failover that starts a replica on a free Node (needs a third Node and a power-off).

## Stack services and server selection (2026-12-14)

| # | Work | State |
| --- | --- | --- |
| 10 | `deploy.replicas` of a stack service (Git Compose stacks and one-click services). `NodeStackComposeMapper` reads it (mapping version 6) and refuses a value above 1 for a service with a volume, a stack volume, or a published port, and a value that is not 1 to 50. `CreateClusterStack::createService()` stores it. A sync takes a changed value by the three-way rule (`NodeStackComposeDiff`), so a value saved on the **Servers** page stays until the file changes `deploy.replicas`. A stack of an older mapping takes the value of the file once. | Done |
| 11 | The stack deploy (`DeployNodeStackJob::deploy()`) first places the missing replicas, or removes the extra ones, with `ScaleNodeWorkload` in partial mode: when the cluster has fewer free servers, it places as many as it can, and the **Servers** page shows the missing ones. Then it deploys the service on each replica, one at a time, and stops at the first failure. | Done |
| 12 | Stack services get **Replicas** on the **Servers** page, and `PATCH /api/v1/cluster-stacks/{uuid}/services/{service}` (`replicas`, `selected_server_uuids`; token abilities `write` and `deploy`). The service list of a stack shows both fields. | Done |
| 13 | Server selection: `node_workload_selected_nodes` (migration `2026_12_14_082724`). No row: any allowed server. Set with checkboxes on the **Servers** page, and `selected_server_uuids` of `PATCH /api/v1/cluster-applications/{uuid}`. Each selected server must be a workload server of the cluster of the workload and of its team, with a CPU architecture of the image. A newly selected server needs `placeResource` (NodePolicy). The selection needs at least as many servers as replicas. | Done |
| 14 | `ScaleNodeWorkload::plan()`: a replica on a server outside the selection is removed, then offline servers, then the newest placements. New replicas go to the selected servers only. `RemoveNodeWorkloadReplicaJob` waits while another replica deploys, and keeps the replica when no other one runs. So a change of the selection moves a replica without downtime. | Done |
| 15 | Automatic failover and **Move** use only the selected servers (`NodeWorkload::unselectedNodeIds()`). | Done |
| 16 | A replica change through the API needs the `deploy` token ability, because a new replica deploys. | Done |
| 17 | Server transfer | Nothing to do: Node models are not transferred |

Checked on dev cluster 1 (Nodes `node-1` and `node-2`, Go Sentinel build) on 2026-12-14:

- A new stack with `deploy.replicas: 2`: the deploy placed the second replica and deployed node-1, then node-2.
- A one-click stack edit from `deploy.replicas: 1` to 2: the second replica was placed, then both replicas were deployed one after the other. Lowering the file to 1 removed the replica on node-2 at the next deploy.
- `deploy.replicas: 2` on a service with a volume was refused with the reason. `replicas: 2` for that service through the API was refused too.
- `PATCH /cluster-stacks/{uuid}/services/web` with only node-2 selected: the replica on node-1 drained and was removed.
- An application on node-1 with only node-2 selected: node-2 deployed first, node-1 was removed after it was healthy. 556 requests through both ingress Nodes during the change, all 200. Both ingress Nodes alternated between the replicas (round robin).
- Refused with a 403 or 422: a token without `deploy`, an unknown server, fewer selected servers than replicas, a missing stack service.
- The failover target with only node-2 selected: none (without the selection: node-1). A **Move** to node-1 was refused.
- The **Servers** page of an application and of a stack service renders the replicas field and one checkbox for each server. The Livewire save stores the selection and shows the selection error under the servers.

Not checked live: a failover that starts a replica on a free selected Node (needs a third Node and a power-off), the database refusal (the dev instance has no cluster database), and a click on the checkboxes in a browser.

## More than one replica on one Node (2026-12-14)

A process that uses one CPU (for example Node.js) can use more CPUs of a Node
only with more containers. So the number of replicas is no longer limited by
the number of Nodes.

### Decision

- **One field.** `replicas` stays the only field. Coolify spreads the replicas
  over the allowed Nodes (the selection, else every allowed Node) first: a new
  replica goes to the allowed Node with the fewest replicas of the workload,
  and on a tie to the least loaded one (`placementNode()`). Only when every
  allowed Node runs one, a Node gets a second one, and so on. The selection
  needs at least one server, not one for each replica.
- **Instance.** A replica is a placement `(workload, Node, instance)`. The
  `instance` is 1, 2, ... for each Node. `node_workload_nodes` and
  `node_workload_set_entries` get the `instance` column (default 1) in their
  key. A deployment, lifecycle, or removal operation keeps it in
  `request.instance` (default 1). A rollout keeps its next placements in
  `request.rollout_placements` (a list of `[node_id, instance]`).
- **Names.** Instance 1 keeps the names of today: containers
  `coolify-<uuid>-main` and `coolify-<uuid>-next`, desired-set ID `<uuid>`.
  Instance *n* > 1 uses `coolify-<uuid>-<n>-main`, `coolify-<uuid>-<n>-next`,
  and the desired-set ID `<uuid>-<n>`. The uuid has no `-`, so the ID parses
  back. So nothing changes for a workload with one replica on each Node.
- **Labels.** Sentinel finds the containers of a set entry by the label
  `coolify.workload`, which must be the set ID. A container of instance *n* >
  1 also gets `coolify.replica-of=<uuid>`. Sentinel publishes the endpoint of
  a container under `coolify.replica-of` when it has one, else under
  `coolify.workload`. So ingress, internal DNS, and the drain see every
  instance as an endpoint of the same workload.
- **Capability.** Sentinel reports `workload.instances.v1` when it publishes
  `coolify.replica-of`. Coolify places an instance above 1 only on a Node that
  reports it.
- **Capacity.** Each instance counts its memory reservation and limit on its
  Node, like a workload of its own.
- **Scale down.** A placement outside the selection goes first, then the
  placements of offline Nodes, then the highest instance of the Node with the
  most instances, then the newest. So the instances of a Node stay 1..*k*.
- **Failover.** A workload with more than 1 replica does not move: Coolify
  removes the placements of the lost Node and places the missing replicas by
  the spread rule above, also on a Node that runs one already. A workload with
  1 replica moves as before. When the lost Node comes back, the replicas stay
  where they are; there is no rebalance.
- **Move.** A **Move** from a Node that runs more than one instance of the
  workload is refused. Change the replicas or the selection instead.
- **Logs and metrics.** Each placement is one block, named with the server and
  `#n` when the server runs more than one instance.

### Implementation (2026-12-14)

| # | Work | State |
| --- | --- | --- |
| 18 | Migration `2026_12_14_090436_add_instance_to_node_workload_placements`: `instance` in the primary key of `node_workload_nodes` and in the unique key of `node_workload_set_entries`. `NodeWorkload::setId()` and `parseSetId()`, `NodeContainerSlot::containerName($workload, $instance)`, `NodeOperation::instance()`, `NodeContainer::instance()` (from the name). | Done |
| 19 | The deploy path works on a placement: `request.instance`, `request.rollout_placements`, the set entries and their IDs, the labels (`coolify.replica-of`), the addresses, the status events, the inventory, the reconciler, the fence, and the convergence checks. Instance 1 keeps its names, set ID, and entry hash. | Done |
| 20 | `ScaleNodeWorkload`: the spread rule (`placementNode()` with the replicas of each Node, and the reservations of the replicas that the Node runs and gets), the remove order, `workload.instances.v1` for an instance above 1. `RemoveNodeWorkloadReplicaJob` removes one placement, counts only the replicas that stay as serving, and marks the placement as leaving, so the reconciler does not deploy it again before the detach. | Done |
| 21 | Failover of a workload with more than 1 replica: new placements by the spread rule, then only the replaced placements of the lost Node go. Their deploys count as active failover work. | Done, not checked live |
| 22 | **Move** from a Node with more than one instance is refused. The **Servers** page groups the replicas by server, **Logs** and **Metrics** show each placement, the Node page shows each application once and acts on all its instances there. The API lists each server once with `replicas`; the logs endpoint takes `instance`. | Done |
| 23 | Sentinel `ddcc68b` (Rust and Go): endpoints under `coolify.replica-of`, the drain count with the same ID, the capability `workload.instances.v1`. Coolify grants it in the Flux credential. | On Sentinel `main`, not pushed, not released. The dev Nodes run a Go build with it |

Checked on dev cluster 1 (Nodes `node-1` and `node-2`, Go Sentinel build `2a51f38`) with the `traefik/whoami` application, with requests through both ingress Nodes during each step:

- Scale 1 to 4: node-2 #1, then node-1 #2, then node-2 #2. All 4 replicas served the same share. 1296 requests, all 200.
- A deploy with 4 replicas: one replica at a time, each to the other slot. 1772 requests, all 200.
- Scale 4 to 1: node-2 #2, node-1 #2, node-2 #1 were removed. 1064 requests, all 200.
- Only node-2 selected, 2 replicas, then 4: both new replicas, then 4, ran on node-2, and node-1 was removed after they served. 1334 requests with 1 failed request (a time-out while the first replica on node-2 started), then 764 requests, all 200.
- Back to 1 replica without a selection, and a second 1 to 4 to 1 cycle after the review fixes: 968 and 1646 requests, all 200. Before the fix of the leaving placement, the reconciler deployed a removed replica again (the deploy failed).
- The **Servers**, **Logs**, and **Metrics** pages render each replica (`node-1 · 2 replicas`, `node-1 #2`). The logs of node-1 #1 and #2 come from the two containers.
- A **Move** from node-1 with 2 replicas is refused with the reason.

Not checked live: the failover of a workload with more than 1 replica, a stack service with more replicas than servers, and the Node page actions with more than one instance.

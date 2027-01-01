# Decision 0039: Automatic failover of cluster workloads

**Status: Accepted, built**

**Date: 2026-11-30**

Closes the open items of [decision 0014](0014-node-placement-and-failure.md)
("Automatic placement" and "Automatic failover and fencing") and roadmap item
P7.

## Context

Today, when a Node goes offline, Coolify waits 180 s
(`NotifyNodeReachability::GRACE_PERIOD_SECONDS`), marks the Node offline,
shows `server offline` on each affected workload, and notifies the team. A
person must then click **Move to another Node**. Most parts of a failover
exist already:

| Part | Where | State |
| --- | --- | --- |
| Offline detection | `NotifyNodeReachability::isOffline()` | Built |
| Recovery move (only without volume data; never from a backup) | `MoveNodeWorkload`, `MoveNodeWorkloadJob` | Built |
| Fencing when the old Node returns (remove the old container, keep its volumes as retained copies) | `FenceRecoveredNodeWorkloads` | Built |
| Target selection (role, network, CPU architecture, memory, deploy check, access grants) | `CreateClusterDockerImageWorkload::placementNode()` | Built, only at create |
| Volume groups of a stack move together | `MoveNodeWorkloadJob::movingGroup()` | Built |
| Per-peer WireGuard handshake times | `network.wireguard.reconcile.v1` result `peers[].latest_handshake_unix_seconds` | Built, stored only as the max |

What is missing is the decision to start a move without a person, and the
safety rules around it.

The main risk is split brain. "Offline" means only "Coolify gets no Flux
heartbeat". The Node can still run and still get user traffic, for example
when only the path from the Node to Coolify is broken. Then:

- a **stateless** workload runs two times for a short time. This is safe. The
  ingress routes of the cluster point to the new container, and fencing
  removes the old one when the Node reconnects.
- a workload **with volumes** writes to two copies of its data: the old
  volume on the old Node and the restored backup on the new Node. The writes
  on one side are lost. This is not safe.

## Decision

### 1. A failover setting on each workload

Each cluster application and cluster stack gets a **Failover** setting
(`node_workloads.is_failover_enabled` and `node_stacks.is_failover_enabled`,
boolean, on by default: **Automatic** or **Manual** in the UI). Cluster
databases always have volumes, so they get no setting and stay manual. A
workload with volume data never moves, whatever its setting:

| Value | Behavior | Allowed for |
| --- | --- | --- |
| `manual` | Today's behavior: notify, a person moves | All |
| `automatic` | Coolify moves the workload when its Node is offline | Workloads without volumes with data |

- Default for a new workload without volumes: `automatic`.
- Default for a new workload with volumes: `manual`.
- Existing workloads get the same rule in the migration: `automatic` without
  volume data, else `manual` (decided 2026-11-30, because Nodes are Beta). A
  cluster that must not fail over uses **Pause automatic failover**.
- The setting text says when to choose `manual`: a singleton worker (a queue
  consumer, a bot with one polling connection) can run two times when the
  witness check misses a partition.
- A stack service uses the setting of its stack. A preview uses `manual`.
- Coolify never restores volumes from a backup, also not by hand (decided
  2026-11-30). A restore loses the writes after the last backup. A workload
  with volume data waits until its Node comes back (decision 0014, amendment
  of 2026-11-30).
- In a stack with `automatic`, only the services without volume data move.
  The services with volume data (and the services that share a volume with
  them, decision 0024) stay, and the notification names them.
- Coolify checks `hasVolumesWithData()` again at failover time and skips a
  workload that has volume data now.
- Changing the setting needs `update` on the workload. The API gets the same
  field.

### 2. When a failover starts

`FailOverNodeJob` (step by step in `FailOverNode`) runs for a Node when all of these are true:

1. The Node is offline (`isOffline()`), and it has been offline for the
   cluster setting **Failover delay** (`node_clusters.failover_delay_seconds`,
   default 30 s, minimum 0 s; was 120 s and 60 s before the amendment of
   2026-12-14). Total time from the last heartbeat to a failover: about
   3.5 minutes by default (was about 7 minutes).
2. **Witness check**: no other online Node of the cluster saw a WireGuard
   handshake from the offline Node in the last 180 s. Coolify asks each
   online Node for its peer handshakes with the existing read-only
   `network.wireguard.inspect.v1` (no Sentinel change). Both times come from
   the clock of the peer. If one peer still sees the Node, the
   Node is alive and only its control path is broken: Coolify does not fail
   over, and it notifies "Coolify lost the connection to *Node*, but other
   servers still reach it. Automatic failover is paused." This check prevents
   split brain in the common case.
3. At least one online Node answered the witness check. A cluster with one
   Node, or a cluster where no other Node answers, does not fail over
   (Coolify cannot tell "Node down" from "Coolify isolated").
4. **Pause automatic failover** is off on the cluster (see 6).

The scheduler checks offline Nodes each minute (`NotifyNodeHealthJob`, after
`NotifyNodeReachability`). A Node gets one failover run for each outage:
`nodes.failover_state` goes from null to `running` with an atomic update, then
to `done`. After a witness veto it is `witnessed`, and Coolify checks again
each minute without a second notification (was 5 minutes). `NotifyNodeReachability` clears
the state when the Node reports again, except while a run is `running`.

### 3. What a failover does

For each workload on the offline Node with failover on:

1. Select a target with `placementNode()` (the same rules as create), without
   the access-grant filter (the system acts, as for webhook builds, see G10),
   and without Nodes that already run the workload.
2. Start a recovery move with `CreateMoveOperation` without a user. The move
   has no volumes to restore.
3. A local image (decision 0030) is copied from another online server that
   built or ran it (`FetchNodeImage::hasOnlineSource()`; before this decision
   `moveBlockedReason()` blocked every recovery move of a local image). When
   only the offline Node has it, Coolify builds the same commit again on an
   online builder (`StartNodeBuild` with `failoverSource`, the rollback build
   of decision 0017), and `PublishBuiltRevision` starts the move when the
   build ends. An image from a registry needs no build.
4. A workload runs on one server, except during a move, so there are no
   other placements to keep.

Order and limits:

- Stack services first, then applications.
- At most 5 moves and rebuilds at the same time for each offline Node
  (`FailOverNode::CONCURRENCY`), so that many moves do not fill the
  memory of one target. `placementNode()` reads memory again before each
  move.
- A move that fails is not retried automatically. The workload stays
  `server offline`, and the notification names it.

### 4. Fencing

Fencing stays as built: when the old Node reconnects, `FenceRecoveredNodeWorkloads`
removes the old containers and keeps the volumes as retained copies.

Coolify does **not** move a workload back when the old Node returns. Moves
back are a manual action (no ping-pong after short outages).

### 5. Notifications

- One notification for each failover run: "*Node* is offline. Coolify moved
  *n* resources to other servers: *list*. *m* resources need you: *list with
  reason*."
- Notification `Failover` (`paused` or `finished`), on the channels of the
  `server_unreachable` event. The unreachable notification says when a
  failover follows.
- The deployment history and the server Activity show the move as
  `Automatic failover` (`NodeOperation::isAutomaticFailover()`: a move
  without a requester).

### 6. Cluster maintenance switch

The **Advanced** page of the cluster gets **Automatic failover**: the delay
and a **Status** of On or Paused (`node_clusters.is_failover_paused`).
Use it for planned work, such as a reboot of several Nodes. Sentinel upgrades
(`UpgradeSentinel`) need no pause: a live Node keeps its WireGuard handshakes,
so the witness check stops a failover also after the 60 s grace period.

### 7. Automatic placement

"Automatic placement" means only the create-time placement of the 0014
amendment plus the failover target selection above. Coolify does not
rebalance running workloads. Rebalancing is out of scope.

## Consequences

- A stateless workload comes back on another Node about 5 minutes after its
  Node dies, without a person.
- A workload with volumes (all databases) never fails over automatically.
  The team gets the notification and recovers it by hand, as today.
- A Node that loses only its connection to Coolify keeps its workloads. The
  team gets a notification, but no failover happens.
- One-Node clusters get no failover.
- A full outage of Coolify does not start failovers. Sentinel keeps the
  workloads running (decision 0026).

## Work

| # | Work | State |
| --- | --- | --- |
| 1 | Migration `2026_11_30_120000_add_automatic_failover_to_nodes` | Done |
| 2 | Setting on the **Servers** page of a cluster application, the **Configuration** page of a stack, and in the API (`is_failover_enabled`) | Done |
| 3 | Witness check with `network.wireguard.inspect.v1` | Done, checked on dev: an online Node is reported alive |
| 4 | `FailOverNode` and `FailOverNodeJob`: triggers, witness, order, concurrency, rebuild of local images | Done |
| 5 | Recovery move without a user, history label | Done |
| 6 | Notification `Failover`, text of `Unreachable` | Done |
| 7 | Cluster settings and API: `failover_delay_seconds`, `is_failover_paused` | Done |
| 8 | Server transfer | Nothing to do: Node models are not transferred |
| 9 | Live test on dev cluster 1 (2 Nodes), 2026-11-30: a hard power-off of the Node of `coolify-examples` (a local built image). Unreachable mail after 3 min, failover 2 min later, move to the other Node in 25 s, finish mail, fencing of the old container when the Node came back, no move back. The first run found a bug: a recovery move refused a local image when the target was its build Node; fixed in `FetchNodeImage::hasOnlineSource()`. Not tested: a cut of only the Flux path (witness veto) and a rebuild | Done |

## Checked

- Default for new workloads without volumes: `automatic` (decided
  2026-11-30).
- No restore from backups, automatic or manual (decided 2026-11-30).
- Existing workloads without volume data become `automatic` after the
  upgrade (decided 2026-11-30).
- Cluster peers use `PersistentKeepalive = 25`
  (`ReconcileNodeClusterNetwork`), so a live peer renews its handshake about
  each 2 minutes even without traffic. A 180 s witness window is safe.

## Amendment of 2026-12-14: shorter waits

A live test on Hetzner (power-off of one of 2 Nodes) showed about 8 minutes
from the power cut to the moved application: about 1.5 minutes until Flux
lost the connection, the 180 s grace period, the 120 s failover delay, and
the minute of the scheduler. The grace period and the delay do not protect
against split brain. The witness check does. So:

| Wait | Before | Now |
| --- | --- | --- |
| Grace period (`NotifyNodeReachability::GRACE_PERIOD_SECONDS`) | 180 s | 60 s |
| Failover delay (default, minimum) | 120 s, 60 s | 30 s, 0 s |
| Witness recheck (`FailOverNode::WITNESS_RECHECK_SECONDS`) | 300 s | 60 s |

The witness window stays 180 s. When the first check comes before it ends,
the Node is `witnessed`, and the next check comes one minute later.
Clusters that still had the old default of 120 s get 30 s. The unreachable
notification also comes 2 minutes earlier.

## Amendment of 2027-01-01: live test of the Go code

A power cut of Node B on dev cluster 1 (2 Nodes) gave these results:

- Only Sentinel stopped: the Node is `witnessed`, one mail says that failover
  is paused, and nothing moves. The ingress still drops the applications of
  this Node after about 2 minutes, because Sentinel no longer renews their
  addresses (120 s).
- Power cut: applications without volume data started on Node A about
  200 seconds later. This includes an image that was built on the cluster, a
  stack service, and a lost replica. Applications with volume data stayed.
- After the Node came back, Sentinel removed the old containers of the moved
  applications. Nothing moved back.
- **Only running applications fail over.** A move starts an application, so a
  stopped one stays where it is and is not in the mail.

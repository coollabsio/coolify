# Decision 0014: Keep explicit placement and recover failed Nodes manually

**Status: Accepted**

**Date: 2026-11-11**

## Context

Today the user selects the Nodes of each cluster application. Decision 0007 has
no automatic failover. Automatic failover of a stateful workload needs fencing:
if a Node is only partly down, two containers can write the same data.

## Decision

- In v5.0, the user selects the Nodes of each application. Coolify does not
  place workloads automatically.
- When a Node goes offline, Coolify does not fail over automatically. It shows
  the state of each affected application and sends a notification.
- The user recovers with **Move to another Node**. A stateless application moves
  at once. An application with volumes restores each volume from its latest
  backup (decision 0009) on the new Node. (Replaced by the amendment of
  2026-11-30: a workload with volume data waits for its Node.)

## Consequences

- An outage of a Node needs a person to act.
- No split brain is possible.

## Amendment (2026-11-16): placement when the user does not select a Node

When the user does not select a Node on the create page, Coolify places the new
application on the allowed Node with the fewest workloads
(`placementNode()`: role, network, CPU architecture, capacity, and the access
grants of the user). A new stack can use **Spread across the cluster**: each
group of services that share a volume goes to one Node, and the other
services go to the least loaded Nodes (decision 0023, step 3). This happens
only when a resource is created. Coolify still does not move a running
workload by itself, and there is no automatic failover (P7).

## Amendment (2026-11-30): no recovery from backups

Coolify never restores data from a backup to recover from a failed Node. A
backup is older than the data on the failed Node, so a restore loses the
writes after the backup, and the old copy and the restored copy go apart.

- A recovery move is possible only for a workload without volume data. Its
  old container is removed when the Node comes back (fencing).
- A workload with volume data (every database, and every application or stack
  service with volume data) cannot move away from an offline Node. The move
  dialog and the API say why. The workload waits until the Node comes back,
  then it can move normally, with a copy of its current data (decision 0007).
- Decision 0009 no longer has a restore. See its amendment.

## Not decided here

- Automatic placement ("any Node").
- Automatic failover and fencing.

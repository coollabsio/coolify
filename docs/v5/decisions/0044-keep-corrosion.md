# Decision 0044: Keep Corrosion for the state that Nodes write

**Status: Accepted**

**Date: 2026-12-07**

## Context

Each Node runs Corrosion, a replicated SQLite store without quorum, over
WireGuard (decision 0005). A review asked to remove it: only Coolify changes
the cluster, Coolify already sends the routes to every Node, so Corrosion only
copies what Coolify sent. While Coolify is down nothing moves, and the proxies
drop a failed container with their own health checks.

That is true for the routes, but not for the other data. Nodes write most of
the rows, and these rows change while Coolify is down:

| Table | Writer | Readers |
| --- | --- | --- |
| `workload_endpoints` | Sentinel of each Node, from local Podman state and events: address, state (`running`, `removing`), health, expiry | Caddy on every ingress Node, internal DNS on every Node |
| `tls_certificates`, `acme_accounts` | The TLS issuer Node | Every ingress Node |
| `acme_challenges` | The TLS issuer Node | Every ingress Node (port 80) |
| `ingress_routes`, `ingress_http_routes` | Coolify, through Sentinel | Every ingress Node |

## Decision

- Keep Corrosion. It moves the state that Nodes write to the other Nodes, also
  while Coolify is down.
- Corrosion holds data, not decisions. It has no locks and no leader. Every
  decision stays in Coolify: placement, failover, and the TLS issuer of a
  cluster.

## Alternatives

- **Coolify sends everything.** Coolify would collect the health of each
  container and each new certificate, and send them to every Node. Coolify
  would then be in the path of every health change and renewal. While Coolify
  is down, DNS would answer with failed containers, and new certificates would
  not reach the other ingress Nodes.
- **Each Node checks each endpoint.** Every Node would probe every container
  of the cluster, so the probes grow with Nodes × containers, and two Nodes can
  see a different state. It does not distribute certificates.
- **A consensus store (etcd, Raft).** It gives locks and a leader, but needs a
  quorum, and a cluster without a majority stops. A small cluster of one or two
  Nodes cannot use it well.

## Consequences

- Rolling deploys (decision 0022), drains, and failover reach every ingress
  Node in seconds, without Coolify.
- Certificates renew and reach every ingress Node while Coolify is down.
- We keep a pinned Corrosion release, its systemd service, and its upgrades.

## Not decided here

- A cluster leader. If one is built later, check again whether it replaces
  Corrosion or only the decisions of Coolify.

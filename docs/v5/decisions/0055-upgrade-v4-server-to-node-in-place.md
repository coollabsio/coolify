# Decision 0055: Upgrade a v4 server to a Node in place

**Status: Rejected (2026-12-16)**

**Date: 2026-12-16**

## Rejected (2026-12-16)

Nodes run only Podman (decision 0045). Decisions 0053, 0054, and 0055 are
rejected together. The text below stays as the record.

Reasons:

- **Security.** Docker gives containers more default capabilities than
  Podman, has no user mapping for each container (the build isolation of
  decision 0006), and is a second owner of the Node firewall.
- **Complexity.** Two engines double the engine code of Sentinel and the test
  matrix. Fresh Docker Nodes alone need about 21 engineer-weeks.
- **Operations.** Docker containers depend on the daemon, so an upgrade of
  Docker needs a drain of the Node. Podman has no daemon.
- A v4 server joins a cluster with **Move to cluster** (decision 0041, with
  the bulk move and the v4 proxy forward). Nodes keep Caddy as the ingress
  (decision 0005).

The comparison that first put these decisions on hold:

Steps for an install with 3 servers, 15 resources, and 12 domains:

| Path | Steps | Engineering |
|---|---|---|
| Upgrade in place (decisions 0053, 0054, 0055) | 21 when the preflight passes | 25 to 35 engineer-weeks |
| Move to cluster today | 87 to 99, a third of them at the DNS provider | built |
| Move to cluster with the amendments of 2026-12-16 (bulk move and the v4 proxy forward in 0041, the DNS status in 0019) | about 13 to 16, all in Coolify | 4 to 6 engineer-weeks |

The improved **Move to cluster** has no downtime with the forward, keeps the
v4 server untouched, and has **Move back**. The upgrade in place often fails
its preflight on real v4 hosts (operating system, cgroup v1, Traefik v2, the
`10.0.0.0/8` Docker pools of the v4 installer, no Docker builds yet), and a
failure on a live host can stop every application on it. Its one advantage is
that no second server is necessary.

Look at this again only when users report that a second server for the move
is a blocker.

## Context

Decisions 0004 and 0041 refused an in-place upgrade: a failure on a live host
stops every application on it, Docker and the Node firewall both write rules,
and Traefik and Caddy both need ports 80 and 443 (decision 0002). A user with
one server must add a second server and move each resource (decision 0041).

The product owner wants a v4 server to join a cluster without stopping its
applications. Each application becomes a cluster workload when the user moves
it.

Three decisions remove most of the old reasons:

- Decision 0054: the converted host is a Docker Node. No Podman on the host,
  and Sentinel and Docker share the firewall through one mark rule.
- Decision 0053: the ingress of Nodes is Traefik. The `coolify-proxy` Traefik
  of the host serves v4 and cluster routes, so ports 80 and 443 do not move.
- The firewall and WireGuard changes of Sentinel already roll back with a
  systemd timer when the Node loses Flux.

## Decision

### Who and which servers

- A team admin or owner starts **Upgrade to Node** on the page of a v4 server.
  They select a cluster of the same team, or create one.
- Coolify refuses the upgrade, with the reason, when:
  - the server is the localhost server (`id = 0`), is a build server, is
    transferred away, or is not reachable;
  - the operating system fails decision 0040, or the host has no cgroup v2;
  - Docker is older than the minimum version of decision 0054;
  - the proxy is not Traefik. The user switches the proxy to Traefik in v4
    first;
  - a Docker network or address pool overlaps the cluster ranges;
  - a port that the Node needs on its mesh address (53, 8080, 8787, the
    WireGuard port, 7800 to 7899) is published by a container.
- **Members.** A member with write access on a resource of the server has root
  on the host (threat model). After the upgrade, the host holds the Flux
  credential and the Corrosion data of the cluster. Coolify lists these members
  and the admin confirms before the upgrade.

### The upgrade

1. Preflight checks as above. Nothing changes on the host.
2. Coolify creates the `Node` with `engine = docker` and
   `legacy_server_id` = the server. The `Server` stays, with its v4 resources.
3. `PrepareNodeHost` in Docker mode installs WireGuard and the host Sentinel.
   It does not install Podman, does not link `/run/docker.sock`, and does not
   change `daemon.json`.
4. Sentinel joins the cluster: WireGuard, the firewall with the mark rule, UFW
   rules, Corrosion, and the discovery DNS, each with the rollback timer.
5. Sentinel writes its routes into its own file in the dynamic directory of
   `coolify-proxy` (decision 0053). The Node is an ingress Node.

If a step fails, the rollback timer restores the host, and Coolify removes the
Node. The v4 containers do not stop in any step.

### While the host is a Server and a Node

- The v4 jobs (`ServerCheckJob`, container status, `StartProxy`, the v4
  Sentinel container, cleanup) keep running for the v4 resources.
- `DockerCleanupJob` never removes images, volumes, or networks with the labels
  of Sentinel.
- `coolify-proxy` keeps its configuration. **Restart proxy** in v4 keeps the
  dynamic file of Sentinel.
- A server transfer of the server is refused while it is linked to a Node.

### Moving a resource on the same host

**Move to cluster** (decision 0041) gets a fast path when the target Node is
the same host:

1. Create the workload, and build or pull its image while the v4 container
   runs.
2. Stop the v4 container. The downtime starts.
3. Adopt the data: each Docker volume and each bind mount under
   `/data/coolify` moves with `mv` into the directory of the new Node volume
   (`volume.adopt.v1`). On one filesystem this takes milliseconds and keeps
   the owners, modes, and attributes. Sentinel writes a marker with the old
   path. Data on another filesystem is copied on the host. Other host paths are
   refused.
4. Deploy the workload and wait until it is healthy. The route of the domain
   moves from the labels of the v4 container to the file of Sentinel. The
   downtime ends. Expected: 10 to 60 seconds.

**Move back** stops the workload, moves the data back with the marker
(`volume.release.v1`), and starts the v4 container. Data written on the cluster
comes back.

### v4 and cluster resources on one host

- A moved workload on the converted host is also connected to the v4 Docker
  networks of its old container, with the old container name as an alias. v4
  containers reach it by the old name.
- The workload uses the embedded DNS of Docker on those networks, so it
  reaches v4 containers by name and `*.coolify.internal` through the discovery
  DNS.
- Coolify shows the resources that the moved resource uses, and recommends
  moving databases first.

### Finishing

When the server has no v4 resources left, **Finish upgrade** removes the link
and the `Server` record. The host stays a Node.

## Consequences

- A user with one server can use clusters without a second server.
- A failure of the network setup is limited by the rollback timer, but a bug in
  it can still cut traffic of every v4 application on the host. The
  end-to-end tests run on a v4 host with running applications and UFW.
- One host is a `Server` and a `Node` for some time. Every v4 job that changes
  the host must respect the Node.
- Estimate: about 10 to 15 engineer-weeks, after decisions 0053 and 0054.

## Not decided here

- Upgrading the localhost server.
- Servers with the Caddy proxy or with no proxy.
- Whether Sentinel takes over and pins the Traefik of the host after
  **Finish upgrade**.
- Moving a group of connected resources in one step.
- Previews and the deployment history (as in decision 0041).

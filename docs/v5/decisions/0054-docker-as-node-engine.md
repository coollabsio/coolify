# Decision 0054: Docker or Podman as the engine of a Node

**Status: Accepted, on hold (2026-12-17)**

**Date: 2026-12-16**

## On hold (2026-12-17)

This decision is on hold. It stays accepted as a design, but it is not built
now.

Reason: a comparison of the steps for an install with 3 servers, 15 resources,
and 12 domains:

| Path | Steps | Engineering |
|---|---|---|
| Upgrade in place (decisions 0053, 0054, 0055) | 21 when the preflight passes | 25 to 35 engineer-weeks |
| Move to cluster today | 87 to 99, a third of them at the DNS provider | built |
| Move to cluster with the amendments of 2026-12-17 (bulk move and the v4 proxy forward in 0041, the DNS status in 0019) | about 13 to 16, all in Coolify | 4 to 6 engineer-weeks |

The improved **Move to cluster** has no downtime with the forward, keeps the
v4 server untouched, and has **Move back**. The upgrade in place often fails
its preflight on real v4 hosts (operating system, cgroup v1, Traefik v2, the
`10.0.0.0/8` Docker pools of the v4 installer, no Docker builds yet), and a
failure on a live host can stop every application on it. Its one advantage is
that no second server is necessary.

Look at this decision again when users report that a second server for the
move is a blocker, or when the Go application (decision 0050) adds a second
container engine for another reason.

## Context

Decision 0045 allows only Podman on Nodes. Its reason: Docker writes its own
iptables or nftables rules for bridges and published ports, and Sentinel owns
the Node firewall (`coolify_cluster`, the mesh NAT, the published ports of
decisions 0016 and 0037). Two owners of the same rules.

The product owner wants Docker as a choice on Nodes, and a v4 server to become
a Node in place (decision 0055). A v4 server runs Docker Engine.

An investigation of 2026-12-16 found:

- Sentinel calls Podman only through the `podman` CLI, at about 70 places,
  all through `host.OutputWithTimeout` (`internal/control/host/process.go`).
  It does not use the libpod API.
- `internal/docker` is a Docker Engine API client (`moby/moby/client`). The
  metrics collector and the log archive use it already, through the
  Docker-compatible socket of Podman.
- Docker 28 and later have bridge gateway modes (`nat-unprotected`), and
  respect a mark: one `DOCKER-USER` rule with the iptables backend, or
  `bridge-accept-fwmark` with the nftables backend (experimental in 29). In
  nftables, a drop in any base chain is final, so Sentinel cannot overrule
  Docker only with accepts in its own table.

## Decision

### Engine

- A Node has an engine: `podman` or `docker`. The user selects it when they add
  the Node. The default is `podman`. A converted v4 server is always `docker`
  (decision 0055).
- Sentinel reports the engine as a capability: `engine.podman.v1` or
  `engine.docker.v1`. A Node reports only the capabilities that its engine
  supports, and Coolify places workloads by them.
- One cluster can have Nodes of both engines. Images move between them in the
  OCI format.
- Docker is not installed or upgraded by Coolify on a converted host; Coolify
  checks the minimum version. On a fresh Docker Node, `PrepareNodeHost`
  installs Docker Engine from the Docker apt repository.

### Sentinel

- A `host.Engine` interface in `internal/control/host` replaces the Podman
  calls: containers, inspect, run, start, stop, remove, events, exec and attach,
  logs, networks, volumes, images, save and load, pull, and secrets. The
  arguments and results are engine-neutral types (`ContainerSpec`,
  `ContainerObservation`).
- Two implementations: `podmanCLI` (the current code, moved) and `dockerAPI`
  (on `internal/docker`).
- **Restarts.** Workload containers get the restart policy `no` on both
  engines. The converger of Sentinel restarts them, and the restore after a
  reboot starts them (decision 0026). Docker does not restart them itself.
- **Secrets.** Docker has no secrets outside Swarm. On a Docker Node, Sentinel
  writes each secret to a tmpfs file under `/run/coolify/secrets/<workload>`
  with the owner and mode of decision 0008, and bind-mounts it read-only. The
  container sees the same path as on Podman.
- **Container socket.** On a Docker Node, `workload.container_socket.v1` mounts
  `/var/run/docker.sock`. The same rules as on Podman apply (decision 0036).
- **GPU.** CDI devices through `DeviceRequests`. The Node reports
  `workload.gpu.v1` only when CDI works.
- **Peer image fetch (0030).** A Docker Node pulls from the peer through a
  forward on `127.0.0.1`, which Docker accepts without TLS, and passes the
  credentials in `X-Registry-Auth`.
- **Builds.** Docker cannot map users for each container, so the build
  isolation of Podman (`--uidmap` and the firewall rule on the build uid range)
  does not work in a container. On a Docker Node, BuildKit runs rootless as a
  host systemd service under the user `coolify-build` with the same subordinate
  uid range, so the firewall rule stays. The result is loaded with `docker
  load`. Until this works, a Docker Node does not report the build
  capabilities, and Coolify builds on another Node of the cluster.

### Network and firewall

- **Mesh network.** Sentinel creates the workload network of the Node as a
  Docker bridge with the subnet of the Node (decision 0014) and
  `com.docker.network.bridge.gateway_mode_ipv4=nat-unprotected`. Containers
  get a fixed IP and the discovery DNS, as on Podman. The masquerade of Docker
  does not apply to mesh traffic, because `mesh_nat` runs first.
- **One owner of the decision.** Sentinel decides in `coolify_cluster`, as
  today. It sets a mark on every packet that it accepts in `forward`. Docker
  lets marked packets through:
  - iptables backend: one rule `-I DOCKER-USER -m mark --mark <mark> -j
    ACCEPT`. Sentinel checks it in each reconcile, because a Docker restart or
    `ufw reload` can remove it.
  - nftables backend: `bridge-accept-fwmark` in `daemon.json`. Coolify does not
    change `daemon.json` on a converted host, because it restarts the daemon.
- **Published ports.** Coolify refuses a published port that Docker already
  publishes on the host. Sentinel reports these ports.
- **UFW.** Sentinel keeps UFW on. When UFW is active, it adds rules with the
  comment `coolify-cluster` for the WireGuard port and for ports 53, 8080, and
  8787 on `coolify0`, and removes them when the Node leaves. This also applies
  to Podman Nodes.
- **Address ranges.** Coolify refuses a Node when a Docker network or a
  `default-address-pools` entry of the host overlaps the cluster CIDR or the
  workload range. The v4 installer sets `10.0.0.0/8` pools, so a cluster CIDR
  for a converted host is selected outside the existing Docker networks.

## Consequences

- A v4 server can be a Node without a second engine on the host.
- Two engines double the test matrix: Docker 28 and 29, both firewall backends,
  UFW on and off.
- The firewall rules of Docker and Sentinel stay in two places. Sentinel checks
  its one foreign rule in each reconcile.
- The Go test fakes of Podman (22 test files) get a second fake for the Docker
  API.
- Estimate: about 12 engineer-weeks (9 to 16).

## Not decided here

- The minimum Docker version. 28 is assumed for the gateway modes and must be
  checked.
- gVisor (`runsc`) on Docker Nodes (decision 0045).
- Rootless Docker.
- Changing the engine of an existing Node.

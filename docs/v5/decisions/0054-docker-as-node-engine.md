# Decision 0054: Docker or Podman as the engine of a Node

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
| Upgrade in place (decisions 0053, 0054, 0055) | 21 when the preflight passes | 30 to 45 engineer-weeks (this decision alone: about 21) |
| Move to cluster today | 87 to 99, a third of them at the DNS provider | built |
| Move to cluster with the amendments for bulk move and the v4 proxy forward (0041) and the DNS status (0019) | about 13 to 16, all in Coolify | 4 to 6 engineer-weeks |

The improved **Move to cluster** has no downtime with the forward, keeps the
v4 server untouched, and has **Move back**. The upgrade in place often fails
its preflight on real v4 hosts (operating system, cgroup v1, Traefik v2, the
`10.0.0.0/8` Docker pools that `scripts/install.sh` sets on the Coolify host,
the v4 proxy on port 8080, no Docker builds yet), and a failure on a live host
can stop every application on it. Its one advantage is that no second server
is necessary.

Look at this again only when users report that a second server for the move
is a blocker.

## Context

Decision 0045 allows only Podman on Nodes. Its reason: Docker writes its own
iptables or nftables rules for bridges and published ports, and Sentinel owns
the Node firewall (`coolify_cluster`, the mesh NAT, the published ports of
decisions 0016 and 0037). Two owners of the same rules.

The product owner wants Docker as a choice on Nodes, and a v4 server to become
a Node in place (decision 0055). A v4 server runs Docker Engine.

An investigation of 2026-12-16 found:

- Sentinel calls Podman only through the `podman` CLI. It does not use the
  libpod API. 52 places start a `podman` process (about 66 different command
  forms). 45 of them use `host.OutputWithTimeout`
  (`internal/control/host/process.go`). 7 stream or attach and manage their
  own pipes: events, terminal, logs, exec, the build `wait`, and the database
  dump and restore. 4 places call `podman` from `PATH` instead of
  `node.Podman` (`system.go`, `net/discovery.go`).
- `internal/docker` is a Docker Engine API client (`moby/moby/client`). The
  metrics collector, the log archive, the push payload, and `cmd/sentinel` use
  it already, through the Docker-compatible socket of Podman. It works on
  Docker Engine without a change.
- Coolify sends the restart policy `unless-stopped` (`DispatchWorkloadDeployment`).
  Sentinel uses the restart policy `no` as the mark of a one-time container
  (`workload/convergence.go`), and the restore after a reboot starts only
  containers with `always` or `unless-stopped` (`workload/restore.go`).
- Coolify does not place workloads by capability. Only the builder selection
  and the image fetch read capabilities. The cluster features in `NodeCluster`
  (container socket, runtime options, ingress, local images) need the
  capability on every Node of the cluster.
- Sentinel sets no packet mark (`meta mark`). Its only mark is a conntrack
  mark of the local DNAT.
- Sentinel and Coolify do not handle UFW or firewalld today, also not on
  Podman Nodes.
- Docker 28.0.1 and later have the bridge gateway mode `nat-unprotected`.
  Docker 29.0 and later have `bridge-accept-fwmark`, on both firewall
  backends. The nftables backend of Docker is still experimental in 29.10.
  In nftables, a drop in any base chain is final. This applies to Docker, UFW,
  and firewalld. The chains of Sentinel run first (priority -5), so a drop of
  Sentinel always wins, and the others can only overrule its accepts.

## Decision

### Engine

- A Node has an engine: `podman` or `docker`. The user selects it when they add
  the Node. The default is `podman`. A converted v4 server is always `docker`
  (decision 0055). Coolify stores the engine on the Node.
- One engine on each host. Coolify refuses a host that has both engines,
  because the socket link of Podman (`/run/docker.sock`) and two firewall
  writers conflict.
- Sentinel reports the engine as a capability: `engine.podman.v1` or
  `engine.docker.v1`, granted through `IssueFluxCredential`. A Node reports
  only the capabilities that its engine supports.
- Coolify places workloads by capability. Placement, scale, failover, and
  move filter the Nodes by the capabilities that the revision needs. A
  cluster feature works when some Node has the capability, not only when every
  Node has it.
- One cluster can have Nodes of both engines. Images move between them in the
  OCI format.
- The minimum Docker version is 29.0. Both firewall backends of Docker are
  supported: iptables and nftables.
- Docker is not installed or upgraded by Coolify on a converted host; Coolify
  checks the minimum version. On a fresh Docker Node, `PrepareNodeHost`
  installs a pinned `docker-ce` and `containerd.io` from the Docker apt
  repository, not the distribution package `docker.io` (Debian 12 has 20.10,
  Debian 13 has 26.1), and holds the packages (`apt-mark hold`). It writes
  `daemon.json` before the first start: `live-restore`, `default-address-pools`
  outside the cluster ranges, a log driver with rotation, `firewall-backend`,
  and `bridge-accept-fwmark`. An upgrade of Docker is a Coolify action that
  drains the Node first, because `live-restore` covers only patch upgrades in
  one `YY.MM` release. The version pin goes into `upstream.json`, with the pin
  of Podman.
- The onboarding guard (`PrepareNodeHost`, `InspectNodeHost`, and
  `Livewire/Node/Onboarding`) refuses a Docker Engine host today. It changes to
  depend on the selected engine. `InspectNodeHost` and `ValidateNode` report
  and check the Docker version, the cgroup version, the firewall backend,
  UFW and firewalld, the Docker networks, the address pools, and
  `userns-remap`. Coolify refuses `userns-remap`.
- `sentinel.service` on a Docker Node has `After=docker.service` and
  `Wants=docker.service`. Sentinel reads the socket path and the data root of
  the engine (`DockerRootDir` or `GraphRoot`) for the free disk space.

### Sentinel

- A `host.Engine` interface in `internal/control/host` replaces the Podman
  calls: containers, inspect, run, start, stop, remove, events, exec and attach,
  logs, networks, volumes, images, save and load, pull, and secrets. The
  arguments and results are engine-neutral types (`ContainerSpec`,
  `ContainerObservation`). The streaming calls (events, logs, exec, attach, and
  the dump and restore pipes) are part of the interface.
- Two implementations: `podmanCLI` (the current code, moved) and `dockerAPI`
  (on `internal/docker`). The Docker implementation lists and then inspects
  each container, because the Docker list has no exit code, start time, or
  restart count. It parses Docker events separately: API 1.52 removed
  `status`, `id`, and `from`, and health comes as `health_status: <state>`.
  It replaces the commands that only Podman has (`exists`, `rm --ignore`,
  `run --replace`) with an inspect and a remove before the create. It
  normalizes the state names of Docker (`restarting`, `removing`, `paused`).
- **Restarts.** Workload containers keep the restart policy `unless-stopped`
  on both engines, and the engine restarts a crashed container. A one-time
  container gets its own field in the revision and the deploy request, and
  the restart policy no longer marks it. The restore after a reboot (decision
  0026) starts the containers from the stored desired set, not from the
  inspect fields of Podman (`StoppedByUser`). On a Docker Node it also runs
  when `dockerd` restarts.
- **Secrets.** Docker has no secrets outside Swarm. On a Docker Node, Sentinel
  writes each secret to a file under `/run/coolify/secrets/<workload>` with
  the owner and mode of decision 0008, and bind-mounts it read-only. The
  container sees the same path as on Podman. Where the values stay across a
  reboot is not decided (see below).
- **Defaults of Docker.** Docker gives a container more capabilities than
  Podman (`AUDIT_WRITE`, `MKNOD`, `NET_RAW`). Sentinel drops them on Docker, so
  that tier 1 of decision 0036 stays the same. Coolify reserves the label
  prefix `com.docker.`. Sentinel sets log rotation on each container. Images
  with the prefix `localhost/` use the pull policy `never` on Docker, because
  Docker reads `localhost` as a registry.
- **Container socket.** On a Docker Node, `workload.container_socket.v1` mounts
  `/var/run/docker.sock`. The same rules as on Podman apply (decision 0036).
- **GPU.** CDI devices through `DeviceRequests`. CDI is on by default in
  Docker 29. The Node reports `workload.gpu.v1` only when CDI works.
- **Peer image fetch (0030).**
  - A Docker Node pulls from the peer through a forward on `127.0.0.1`, which
    Docker accepts without TLS, and passes the credentials in
    `X-Registry-Auth`. It removes the transfer tag with `ImageRemove`.
  - A Docker Node serves an image from `docker save` (an OCI layout in a tar),
    not from `podman save --format oci-dir`. The blobs can be compressed with
    the containerd image store, so the layer skip of decision 0030 works
    differently.
  - Sentinel compares images by the digest of the image config. With the
    containerd image store, the image ID of Docker is the manifest digest.
    Sentinel also stops adding `sha256:` to an ID that has it already.
- **Builds.** Docker cannot map users for each container, so the build
  isolation of Podman (`--uidmap` and the firewall rule on the build uid range)
  does not work in the same way. How builds run on a Docker Node is not decided
  (see below). Until it works, a Docker Node does not report the build
  capabilities, and Coolify builds on another Node of the cluster.

### Network and firewall

- **Workload network.** Sentinel creates the workload network of the Node as a
  Docker bridge with the `/24` of the Node (`AssignNodeToCluster`, from
  `198.18.0.0/15`), the bridge name `coolify-wl`, and
  `com.docker.network.bridge.gateway_mode_ipv4=nat-unprotected`. Containers
  get a fixed IP and the discovery DNS. On Docker, the embedded DNS
  (`127.0.0.11`) forwards to the discovery DNS, and the container names of the
  network resolve first, as with aardvark on Podman. The masquerade of Docker
  does not apply to mesh traffic, because `mesh_nat` (srcnat-5) runs first.
- **Traffic into and out of the workload bridge.** With `nat-unprotected`,
  Docker accepts the traffic of the bridge. Sentinel decides in
  `coolify_cluster`, as today.
- **Traffic that does not touch a Docker bridge.** Docker sets the `FORWARD`
  policy to drop with the iptables backend, and sets it again on each
  firewall reload. This drops the forward from `eth0` to `coolify0` (the
  published ports of decision 0037 that point to another Node). Sentinel sets
  a mark (`meta mark`, with a mask) on the forwards that it accepts, and
  `bridge-accept-fwmark` in `daemon.json` lets them through on both backends.
  On a converted host, where Coolify does not change `daemon.json`, Sentinel
  adds one rule `-I DOCKER-USER -m mark --mark <mark> -j ACCEPT` and checks it
  in each reconcile, because a Docker restart or `ufw reload` can remove it.
  A converted host with the nftables backend and without
  `bridge-accept-fwmark` is refused.
- **Support of the nftables backend.** Docker documents that rules that other
  tools create with `nft` are not supported on a host with Docker. Sentinel
  writes its rules with `nft`. The tests of both backends must show that the
  rules of Docker and Sentinel work together after a restart of Docker and a
  reload of the firewall.
- **Published ports.** Docker publishes ports with a DNAT at the same priority
  as `coolify_cluster_nat` (`dstnat`), so the order is not defined. Sentinel
  reports the ports that Docker publishes, Coolify refuses a published port
  that collides with one, and Sentinel checks again on each Docker event,
  because a v4 deployment can publish a port later.
- **UFW and firewalld.** Not handled on any Node today. Not part of the first
  work; it is done when the hold ends, for Podman and Docker Nodes. A full
  solution needs `ufw allow` rules for the WireGuard port, 80 and 443, the
  published ports, the transfer ports 7800 to 7899, and port 53 on the
  workload bridge (not on `coolify0`), and `ufw route allow` rules for the
  forwarded traffic. Port 8080 of Corrosion is local to the Node and needs no
  rule. With firewalld, `coolify0` and the workload bridge go into a trusted
  zone.
- **Address ranges.** Sentinel reports the subnets of the Docker networks and
  the `default-address-pools` of the host. Coolify refuses a Node when they
  overlap the cluster CIDR or the workload range, and selects a cluster CIDR
  outside them. Today the cluster CIDR always comes from
  `10.240.0.0/12`, inside `10.0.0.0/8`, the pool that `scripts/install.sh`
  sets on the Coolify host. Remote v4 servers keep the default pools of Docker.

## Consequences

- A v4 server can be a Node without a second engine on the host.
- The change of the restart policy and the placement by capability also
  change Podman Nodes.
- Two engines double the test matrix: Docker 29 with both firewall backends,
  and later UFW and firewalld on and off. A Docker test VM (Ubuntu 24.04 with a
  pinned `docker-ce`) and a Docker profile in `config/development-qemu.php`
  are necessary.
- The firewall rules of Docker and Sentinel stay in two places. Sentinel checks
  its one foreign rule in each reconcile.
- The Go test fakes of Podman (22 test files, about 10 with a fake binary) get
  a second fake for the Docker API. The Coolify tests of onboarding and host
  preparation (`NodeHostScriptSudoTest`, `NodeOnboardingTest`,
  `DevelopmentQemuVmTest`, `ServerModeValidationTest`) get Docker cases.
- The decisions that name Podman get amendments: 0001, 0004, 0006, 0008, 0022,
  0023, 0026, 0027, 0028, 0030, 0035, 0036, 0038, and 0040.
- Estimate: about 21 engineer-weeks (17 to 27) for fresh Docker Nodes. Sentinel
  about 8, network and firewall without UFW and firewalld about 3, Coolify
  (engine, install, guard, placement) about 5, tests and test VMs about 3.
  Converted v4 hosts (decision 0055) and UFW and firewalld come on top.

## Not decided here

- Where the secret values of a Docker Node stay across a reboot: files on
  disk with mode 0600, tmpfs with a new deploy from Coolify after the reboot,
  or encrypted values in the desired set.
- How builds run on a Docker Node: no builds, a rootless BuildKit container
  with a high `--user` inside the build uid range, or BuildKit as a systemd
  service on the host under the user `coolify-build`. The limits of decision
  0035 and the adoption after a restart of decision 0006 apply to the choice.
- The conflict of port 8080 on a converted host: the v4 proxy publishes
  `8080:8080`, and the API of Corrosion binds port 8080 on the mesh address
  (decision 0055).
- gVisor (`runsc`) on Docker Nodes (decision 0045).
- Rootless Docker.
- Changing the engine of an existing Node.

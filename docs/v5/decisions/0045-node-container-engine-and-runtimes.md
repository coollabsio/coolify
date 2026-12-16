# Decision 0045: Podman on Nodes, crun by default, and gVisor as an option

**Status: Accepted, gVisor not built**

**Date: 2026-12-07**

## Context

Nodes run our Podman build (`coollabsio/podman`) with systemd. It pins `crun`
as the OCI runtime and `conmon`. Decision 0004 keeps Docker on v4 servers.

A review asked for Docker as an engine on Nodes, so that v4 servers can join a
cluster, and for gVisor (`runsc`) for workloads that need more isolation.

Docker manages its own iptables and nftables rules for bridges and published
ports. On a Node, Sentinel owns the firewall (`coolify_cluster`), the mesh
NAT, and the published ports (decisions 0016 and 0037). Both on one host make
two owners of the same rules.

gVisor runs the container on a kernel in user space. It blocks most kernel
attacks from a container. It has limits: not every system call works, file and
network input and output are slower, and GPU and host devices need extra
modes.

## Decision

- **Engine.** A Node runs only Podman. Docker on Nodes is refused. v4 servers
  keep Docker (decisions 0004 and 0041).
- **Default runtime.** `crun`, as pinned in our Podman build. A workload does
  not select it.
- **gVisor.** A workload gets **Runtime**: `default` or `gVisor`.
  - Sentinel installs a pinned `runsc` with its checksum on the Node, and the
    Node reports `workload.runtime.gvisor.v1`. Coolify places a gVisor
    workload only on Nodes that report it.
  - A gVisor workload cannot mount the container socket, use GPU, `privileged`,
    or the isolation keys for team admins (decision 0036). The save shows each
    reason.
  - The default is `default`. A team admin can change it.

## Consequences

- One engine on Nodes, and one owner of the Node firewall.
- A workload that runs untrusted code can use gVisor.
- Some images fail or are slower on gVisor. The user selects it for each
  workload, and can change it back.

## Not decided here

- A gVisor default for a cluster or team.
- gVisor for builds.
- Rootless Podman on Nodes.

## Amendment (2026-12-16): Docker on Nodes (rejected)

Decision [0054](0054-docker-as-node-engine.md) replaces the **Engine** item. A
Node runs Podman or Docker. Sentinel decides in `coolify_cluster` and Docker
lets the marked packets through, so the firewall has one owner of the
decisions. The default runtime and gVisor stay as decided here, for Podman
Nodes.

Rejected on 2026-12-16, with decisions 0053, 0054, and 0055. Nodes run only
Podman, and the earlier rules of this decision apply.

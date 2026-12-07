# Decision 0040: Run Nodes only on operating systems with security updates

**Status: Accepted**

**Date: 2026-12-07**

## Context

A Node runs workloads of many users and is part of a cluster network. A Node
with a kernel or system libraries that get no more security fixes puts the
other Nodes of the cluster at risk.

The kernel version does not show if a kernel gets security fixes. Vendors
maintain their own kernels: RHEL 8 has kernel 4.18 and gets Critical and
Important fixes until 2029, but kernel.org ended 4.18 in 2018. The vendor
life cycle of the release is the only reliable source.

Some releases still get security fixes but cannot be Nodes for technical
reasons. RHEL 8 and its rebuilds have no bridge connection tracking (the
workload firewall needs it) and glibc 2.28. TencentOS 3 has no WireGuard and
glibc 2.28.

## Decision

- A Node runs only an operating system release that still gets free security
  updates from its vendor, kernel included. A paid extended plan (Ubuntu ESM,
  Debian ELTS, SUSE LTSS, RHEL ELS) does not count. Debian LTS is free and
  counts.
- The release must also meet the technical requirements of a Node: glibc 2.34
  or later, cgroup v2, WireGuard in the kernel, nftables bridge connection
  tracking (kernel 5.3 or later), systemd, and an `amd64` or `arm64` CPU.
- These rules decide which releases can be supported. The first release
  supports fewer: only Ubuntu 22.04 LTS and later LTS releases, and Debian 12
  and later. Each
  other distribution family needs its own work (package manager, SELinux,
  firewalld, NetworkManager, no systemd-resolved) and its own tests, so it
  comes in a later release, one family at a time.
- Refused: every release without free security updates, for example
  Ubuntu 20.04 and older and Debian 11 and older. RHEL 8, its rebuilds, and
  TencentOS 3 cannot be supported later either, for the technical reasons
  above.
- When a release loses its free security updates, the next Coolify release
  raises the minimum for it (Ubuntu 22.04: 2027-04).

## Consequences

- `PrepareNodeHost` accepts only `ID=ubuntu` with an LTS `VERSION_ID` (an
  even year and `.04`) of 22.04 or later, and `ID=debian` with `VERSION_ID`
  12 or later (`/etc/os-release`). It refuses every other system, also one without `VERSION_ID` (Debian testing),
  with a clear message. It installs packages only with `apt-get`.
- The install paths for dnf, yum, and zypper, and the SELinux labels of the
  Podman tools, were removed. They come back with the release that supports
  those systems. The SELinux commands, tested on Rocky Linux, are in the
  SELinux section of the github.com/coollabsio/podman README.
- `PrepareNodeHost` checks features, not kernel versions: cgroup v2 and a test
  WireGuard link.
- Ubuntu 22.04 (glibc 2.35) and Debian 12 (glibc 2.36) need the Corrosion
  build for glibc 2.34 of github.com/coollabsio/corrosion, because the upstream
  binaries need glibc 2.39.
- Interim Ubuntu releases (for example 25.04) are refused: they get security
  updates for 9 months only.
- There is no userspace WireGuard (`wireguard-go`) fallback. Ubuntu and Debian
  kernels have WireGuard. In an LXC container (for example on Proxmox), the
  container cannot load kernel modules: load the `wireguard` module on the
  host (`modprobe wireguard`, and add it to `/etc/modules-load.d/`). LXC hosts
  are not tested.
- A Node that is already in a cluster keeps running when its release ends.
  Only a new preparation (onboarding, or a Podman upgrade) refuses it.

## Not decided here

- A warning for existing Nodes whose release has ended.
- The order of the later families (RHEL 9 and its rebuilds, Amazon Linux 2023,
  Fedora, SLES 15 SP7, openSUSE Leap 16, Arch Linux).

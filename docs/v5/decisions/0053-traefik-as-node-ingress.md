# Decision 0053: Traefik as the ingress of Nodes

**Status: Accepted, not built**

**Date: 2026-12-16**

## Context

Each ingress Node runs Caddy as a host systemd service on ports 80 and 443
(decision 0005). Sentinel renders the routes of `ingress.reconcile.v1` into
Caddy JSON and loads it through the admin socket (decision 0031). CertMagic in
Sentinel issues the certificates (decision 0049). Caddy only loads them as
files.

A v4 server runs Traefik (`coolify-proxy`) on ports 80 and 443. It reads the
labels of the containers and the files in `/data/coolify/proxy/dynamic`.

The product owner wants a v4 server to become a Node in place, without
stopping its applications. With Caddy, Traefik and Caddy both need ports 80
and 443 on that host (decision 0002). This needs a handover: Traefik forwards
the migrated domains to Caddy on other ports until the last v4 application
moves, the certificates are imported, and a final switch moves the ports.

## Decision

- **Engine.** Every ingress Node runs Traefik instead of Caddy. One ingress
  implementation for all Nodes. A cluster does not mix Caddy and Traefik.
- **Configuration.** Sentinel renders the same route list into a Traefik
  dynamic file and writes it atomically into a directory that the file
  provider watches.
- **Certificates.** CertMagic in Sentinel stays the only issuer (decision
  0049). Sentinel writes the certificates of routed domains to files, and the
  dynamic file lists them in `tls.certificates`. Traefik does not run ACME for
  cluster domains.
- **Route options.** Each option of decisions 0031, 0051, and 0052 maps to a
  Traefik feature:

  | Option | Traefik |
  |---|---|
  | Proxy to the healthy endpoints, local first | `loadBalancer` servers in a `failover` service |
  | Basic auth (bcrypt) | `basicAuth` middleware |
  | IP allow list | `ipAllowList` middleware |
  | Request and response headers | `headers` middleware |
  | Compression | `compress` middleware |
  | Strip prefix | `stripPrefix` middleware |
  | Sticky sessions | `loadBalancer.sticky.cookie` |

- **Pages.** Traefik has no static response. Sentinel serves the maintenance
  page, the error pages (502, 503, 504), and the page for an unknown host on a
  loopback port. The `errors` middleware and a catch-all router send to it.
- **Fresh Nodes.** Sentinel installs a pinned Traefik binary with its checksum
  and runs it as a systemd service, as it does for Caddy today.
- **Converted v4 hosts.** The existing `coolify-proxy` Traefik serves both the
  v4 applications and the cluster routes. Sentinel writes only its own file in
  the dynamic directory. No port handover and no certificate import. A v4
  domain keeps the ACME of Traefik until its application moves.

## Consequences

- The in-place upgrade needs no change of ports 80 and 443 and keeps the client
  IP, because no proxy forwards to another proxy.
- Traefik gives HTTP/3, TCP and SNI routers, and PROXY protocol on Nodes.
- The Caddy renderer, its golden tests in `ingress/testdata`, and decisions
  0005, 0031, 0051, and 0052 are changed to Traefik. Estimate: 3 to 5
  engineer-weeks.
- On a converted host, the user can edit the proxy Compose file and its
  Traefik version is not pinned. A broken edit stops v4 and cluster traffic.

## Not decided here

- Whether Traefik has a passive health check like the one of Caddy
  (`max_fails 1`, `fail_duration 5s`). Without one, a dead endpoint gets
  traffic until the next active check.
- Whether Sentinel takes over the Traefik of a converted host after the last
  v4 application moves, and pins its version.
- How existing clusters switch from Caddy to Traefik.
- Docker as an engine on Nodes and the in-place upgrade itself. They change
  decisions 0004, 0041, and 0045 and need their own decisions.

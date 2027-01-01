# Decision 0051: Sticky sessions for cluster applications with replicas

**Status: Accepted, built in Coolify; Sentinel behind `ingress.sticky_sessions.v1`**

**Date: 2026-12-14**

## Context

Decision 0042 gives a cluster application more than one replica. Each ingress
Node runs Caddy (decision 0005), and Caddy balances the requests of a route
round robin over the healthy replicas that Sentinel reads from
`workload_endpoints` in Corrosion. A visitor gets a different replica on each
request.

Many applications keep state in the memory or on the disk of one container:

- Sessions in memory or in files (PHP file sessions, Express memory store).
- Uploads in more than one request (chunked or resumable uploads).
- WebSocket or long-polling state that a later HTTP request needs, such as the
  Socket.IO handshake.

These applications break with more than one replica: a visitor loses the
login, an upload fails, a WebSocket handshake goes to another replica. The
best fix is to store the state outside the application (Redis, a database, S3).
Not every application can do that.

v4 has a load balancer setting on the Scaling page of an application:
`load_balancer_strategy` (round robin, least connections, client IP, and
others), `is_sticky_session_enabled`, `sticky_session_cookie_name` (default
`lb`, `^[a-z][a-z0-9_-]{0,63}$`), and `sticky_session_max_age` (60 to
31536000 seconds, null until the browser closes). v4 turns them into Traefik
or Caddy labels of the server proxy.

## Decision

- **Cookie selection in Caddy.** Each route of a workload with sticky sessions
  gets the Caddy `cookie` selection policy in its `reverse_proxy`. The first
  response sets a cookie with a hash of the upstream. Later requests with the
  cookie go to the same upstream.
- **Fields.** `node_workloads` gets the v4 columns: `is_sticky_session_enabled`
  (default false), `sticky_session_cookie_name`, and `sticky_session_max_age`
  (seconds, null until the browser closes, with no default: a session cookie
  starts a visitor on a fresh replica after a browser restart). A save that
  turns sticky sessions on without a cookie name generates one (`lb_` and 10
  random lowercase letters and digits), so the cookie neither names the load
  balancer nor collides with the cookie of another application on the same
  parent domain. An old row without a name uses `lb`. The
  Scaling page has a **Load balancer** section after **Replicas** with
  **Sticky sessions**, **Cookie name**, and **Max age**, saved with the shared
  unsaved-changes bar. The API sets them with
  `PATCH /cluster-applications/{uuid}/domains` and returns them with the
  application. `UpdateNodeWorkloadProxyOptions` validates and saves them like
  the proxy options of decision 0031, with the v4 rules, and queues a network
  revision. The ingress Nodes apply a change without a redeploy.
- **Route fields.** `BuildNodeClusterIngressRoutes` adds three fields to each
  normal route of a workload with sticky sessions, never to a redirect route.
  It sends them also with one replica, because a scale does not rebuild the
  routes; with one upstream the cookie changes nothing:
  - `sticky_session_cookie_name`: the cookie name. Empty or absent turns it
    off. Sentinel accepts `^[a-z][a-z0-9_-]*$`, 1 to 64 characters.
  - `sticky_session_max_age_seconds`: 0 or absent lasts until the browser
    closes, at most 31536000.
  - `sticky_session_secret`: the key of the cookie hash, 16 to 128 printable
    ASCII characters.
- **Capability gate.** The fields are sent only when every Node of the cluster
  reports `ingress.sticky_sessions.v1`. Every ingress Node must set and read
  the same cookie. The Scaling page names the Nodes that need a newer Sentinel
  and disables the fields.
- **Same cookie on every ingress Node.** The secret is
  `hash_hmac('sha256', 'sticky-session:'.$workload->uuid, APP_KEY)`, 64 hex
  characters, with no column. The upstream dial address of a replica is its
  container IP on the cluster network, the same on every Node. So with the
  same secret every ingress Node computes the same hash for a replica, and a
  visitor that DNS sends to another ingress Node stays on the replica.
- **Secure flag.** Sentinel sets the `Secure` flag on the cookie only on a host
  that is HTTPS only. A host that also serves HTTP gets a cookie without it,
  so that the cookie works on both schemes.
- **Fallback.** When the replica of a cookie is gone or unhealthy, Caddy picks
  a replica round robin and sets a new cookie.
- **Previews and databases.** A preview has one replica and a database has no
  domain, so neither gets the setting.
- **Move to cluster.** Decision 0041 maps the three v4 columns to the
  workload. A v4 strategy other than round robin is listed as lost.

## Options compared

- **Client IP hash.** Wrong behind a CDN or a proxy: every visitor of one
  proxy address goes to one replica, and a visitor whose address changes
  (mobile networks, IPv6 privacy addresses) loses the replica. Each ingress
  Node also sees the address that reaches it, so the result can differ between
  ingress Nodes.
- **Least connections.** Caddy counts the connections of one Node only. With
  more than one ingress Node the counts do not show the load of a replica, and
  it does not keep a visitor on one replica.
- **The other v4 strategies.** Not ported now. Round robin with optional sticky
  sessions covers the common case. A later decision can add them as route
  fields with their own capability.
- **A random secret in a column.** Works too, but needs a column, a transfer
  decision, and a rotation path. The derived secret needs none of them.

## Consequences

- A rotation of `APP_KEY` changes the secret. Every visitor gets a new replica
  one time.
- On a cluster with a Node on an older Sentinel, ingress balances round robin.
  The setting is saved and applies when every Node reports the capability.
- When a replica stops (scale down, a move, a failed Node), its visitors go to
  another replica and lose the state that the old replica kept in memory.
- A deploy updates one replica at a time (decision 0042). The container IP of a
  replica changes with the new slot, so its visitors get a new replica after
  the deploy of that replica.
- The secret is in the route list of each `ingress.reconcile.v1` request, like
  the basic auth hash. It protects only the cookie value, not data.

## Not decided here

- Other balancing strategies and per-route weights.
- Sticky sessions for TCP and UDP published ports.

# Decision 0041: Move v4 resources to a cluster one at a time

**Status: Accepted, built (applications, databases, Compose applications, and one-click services)**

**Date: 2026-12-07**

## Context

Decision 0004 keeps v4 servers and Nodes as two permanent models, and a v4
server does not join a cluster. Its first amendment of 2026-12-07 said that the
operator creates every resource again on the cluster and moves the data by
hand. For a team with many applications, this is a reason not to use clusters,
or to leave Coolify. The move from v3 to v4 had no migration, and users did not
accept it.

Two other paths were discussed:

- **Upgrade a v4 server in place to a Node.** The server gets the new engine,
  firewall, and WireGuard while its containers run. A failure on a live host
  stops every application on it, and Docker and the Node firewall both write
  nftables rules on the same host. Refused.
- **Move each resource on its own.** The v4 server keeps running. The user
  moves one resource when it suits them, and can move it back. Accepted.

Most of the parts exist: cluster resources for every v4 resource type,
`placementNode()`, the database import of decision 0034 (`database.import.v1`
through a one-time Flux download), and the column list of
`ServerTransferCoverage`, which records every column of the v4 resources.

## Decision

- **A second server is necessary.** A Node is a new server. A v4 server stays a
  v4 server, also when it is empty. A user with one server adds a Node, moves
  the resources, and can then delete the v4 server.
- **Move to cluster.** The page of a v4 application, database, or service gets
  **Move to cluster**. The user selects the cluster, the project and
  environment (default: the same), and the Node, or lets Coolify place it.
  One resource moves at a time. Other resources of the v4 server keep running.
- **Check before the move.** Coolify checks the resource against the rules of
  the cluster before it changes anything: build pack, Compose keys (decisions
  0028 and 0036), custom Docker options (0032), CPU architecture (0020), and
  the capabilities of the target Nodes. When a check fails, the dialog lists
  each reason, and nothing changes. Nixpacks applications cannot move; the
  dialog tells the user to change the build pack first.
- **Steps.**
  1. Coolify creates the cluster resource, stopped, from the v4 settings:
     source, build settings, environment variables, secrets, domains, health
     check, scheduled tasks, backup schedules, tags, and access grants.
  2. Coolify copies the data while the v4 resource still runs (first pass).
  3. Coolify stops the v4 resource and copies the data again (second pass).
     The downtime starts here.
  4. Coolify deploys the cluster resource and waits until it is healthy.
  5. Coolify moves the domains. With managed DNS records (decision 0019),
     Coolify changes the records to the ingress Nodes. When the token of a
     managed record has automatic DNS off, Coolify keeps the record unchanged,
     so the domain works until the user changes it. Without managed records,
     the move shows the records that the user must change.
  6. The v4 resource stays stopped, with its data, for 7 days. **Move back**
     starts it again and stops the cluster resource. After 7 days, Coolify
     deletes the v4 resource and its volumes.
- **Data.** A database moves as a dump: a v4 backup dump through SSH, then
  `database.import.v1` on the Node. Other volumes move as a `tar` stream from
  the v4 server through SSH and a one-time Flux download to a new Sentinel
  command `volume.import.v1`. Both passes go through the Coolify host,
  because the v4 server is not in the WireGuard mesh. A failed copy stops the
  move and starts the v4 resource again.
- **Mapping.** One mapper for each v4 type writes the cluster resource. A
  coverage test, like `ServerTransferCoverage`, fails when a column of a v4
  resource has no decision: mapped, or not moved with a reason. Columns that
  are not moved and that the user loses are listed in the move dialog.
- **Authorization.** The user needs `update` and `delete` on the v4 resource,
  `create` in the target environment, and `NodePolicy::placeResource` on the
  target Node. The API gets the same action (decision 0029).
- **Order of the work.** Docker image applications and databases first, then
  Git applications, then Compose applications and one-click services (the
  conversion that decision 0023 postponed).

## Consequences

- A user can move to clusters without creating resources again by hand.
- Each resource has downtime from the second copy until the domains point to
  the cluster, plus the DNS time when Coolify does not manage the records.
- Large volumes are slow, because the data goes through the Coolify host.
- Each new v4 column needs a move decision, the same as a server transfer.

## Not decided here

- A direct copy from the v4 server to the Node, without the Coolify host.
- Preview deployments and deployment history. A move starts with no history.

## Amendment (2026-12-10): databases move as a volume copy

A database moves as a raw copy of its data volume, not as a dump with
`database.import.v1`. The cluster database uses the same image and the
credentials of the v4 database. Reasons:

- The copy fits the two passes: the first copy while the database runs, the
  second after the stop. A dump has no second pass that copies only the
  changes.
- It works for every engine, also ClickHouse, which has no dump on Nodes.
- The users, roles, and configuration of the database stay.

The first copy of a running database can be inconsistent. The second copy,
after the stop, replaces it, so the cluster database starts from a clean
shutdown.

A Git application builds its image (`skip_deploy`) while the v4 application
still runs. The deploy after the stop uses the built revision, so the build is
not downtime.

Move back starts the v4 resource with the data of the moment of the move.
Data that changed on the cluster after the move stays on the cluster resource.


## Amendment (2026-12-14): Compose applications and services move as a stack

A Docker Compose application (from Git or from a raw Compose file) and a
one-click service move as one cluster stack (decision 0023), not as one
cluster resource per service.

- **One server.** All services of the stack go to one Node. Services that
  share a volume must stay together (decision 0024), and one Node keeps the
  copy and the downtime simple. The check refuses the move when no Node of
  the cluster can run every image of the stack.
- **Compose check first.** The stack mapper (decisions 0028 and 0036) parses
  the Compose file before anything changes. Keys that Nodes cannot run, such
  as `privileged`, `network_mode`, `pid`, or the Docker socket, refuse the
  move with the reason. The v4 resource keeps running.
- **Same variables.** The stack gets the values of the v4 variables, so
  generated passwords and keys stay. A generated v4 domain of the v4 server
  IP gets a new generated cluster domain. Other domains stay.
- **Volumes.** Each named volume, relative bind mount, and host bind mount of
  the stack gets the data of its v4 source. A volume that two services share
  copies once. An anonymous volume, or a volume with no v4 record, starts
  empty.
- **Domains after the deploy.** The stack services have no domains until the
  stack is deployed and healthy. Then Coolify moves the domains, the same as
  for an application. Move back removes them from the stack again.
- **Builds are downtime.** The services with `build:` build in the stack
  deploy, after the v4 stop. A stack has no build before the stop.
- **Lost settings.** The settings of the services and their databases that a
  stack does not have (for example, service database backups and image
  overrides of a Compose application) show in the move dialog.

## Amendment (2026-12-16): in-place upgrade (rejected)

Decision [0055](0055-upgrade-v4-server-to-node-in-place.md) replaces "A second
server is necessary" and the refusal of the in-place upgrade in the context.
**Move to cluster** stays, and gets a fast path when the target Node is the
same host: the data moves with `mv` instead of a copy through the Coolify host.

Rejected on 2026-12-16, with decisions 0053, 0054, and 0055. Nodes run only
Podman, and the earlier rules of this decision apply.

## Amendment (2026-12-16): move all resources of a server (not built)

- **Move all resources.** The page of a v4 server gets **Move all to
  cluster**. The user selects the cluster and the target Node, or lets Coolify
  place each resource. The project and environment of each resource stay the
  same.
- **One check first.** Coolify checks every resource against the rules of the
  cluster before it moves the first one, and shows one list: the resources
  that can move, and each refused resource with its reason. The user confirms
  the list one time.
- **Order.** Databases move first, then the other resources, in the order of
  their dependencies when Coolify knows them (`depends_on` of a stack, and the
  connections of decision 0004). The resources move one after the other, each
  with the steps of a single move.
- **Failures.** When one resource fails, Coolify moves it back, continues with
  the next one, and shows the failed resources at the end. A failure does not
  move back the resources that moved.
- **Move back.** Each resource keeps its own **Move back**. There is no move
  back of the whole server.
- A move of all resources of a project is not decided.

## Amendment (2026-12-16): forward from the v4 proxy until DNS changes (built)

The domain of a moved resource still points to the v4 server until the user or
Coolify (decision 0019) changes its DNS record, and clients keep a cached
answer (the record TTL, and up to 30 minutes for a negative answer). Until
then, the v4 proxy forwards the domain to the cluster, so these clients do not
get a 404 from the v4 proxy.

- **Forward (built).** At the end of a completed move, after the domains and
  the certificates moved, Coolify writes `coolify-move-<move uuid>.yaml` into
  `<proxy>/dynamic/` of the v4 Traefik. Traefik watches the directory, so no
  restart is necessary. For each domain of the cluster resource:
  - HTTPS: a router on the `https` entrypoint with `Host` (and the path of the
    route), TLS with `certResolver: letsencrypt`, so Traefik uses the
    certificate that it already has, and a priority above every label router
    and below the ACME challenge router. Its service sends the request to
    `https://<ip>` of each ingress Node with the original `Host`, a servers
    transport with the domain as SNI and a dial timeout of 3 s, a passive
    health check that skips a failed Node for 60 s, and a retry middleware
    that sends a request once more to the other Node when the connection
    fails. A powered-off Node drops packets, so without the dial timeout and
    the retry a request waits 30 s and gets 504 (tested 2026-12-16). HTTP/1.1,
    HTTP/2, and HTTP/3 of the client end at Traefik, so all three work. A
    router on `http` redirects to HTTPS, as before the move.
  - HTTP: a router on `http` to `http://<ip>` of each ingress Node.
  - The v4 resource is already stopped, so the file takes over its domains.
  This replaces the TCP passthrough with PROXY protocol of the first draft:
  the v4 proxy terminates TLS with its own certificate, which also works for
  HTTP/3, and the Nodes need no PROXY protocol listener.
- **Certificates before the DNS change (built).** After the domains move,
  Coolify copies the certificate of each HTTPS domain from the v4 proxy to the
  cluster, so the cluster has it before DNS changes
  (`ClusterMoveCertificates`). No ACME challenge goes through the forward:
  Traefik answers every challenge with its own router (priority
  `math.MaxInt`), unless the entrypoint sets `allowACMEByPass`, and that needs
  a restart of each v4 proxy.
  - Traefik: the entry of `<proxy>/acme.json` whose main domain or SANs cover
    the domain, also as a wildcard. Caddy: the files of
    `<proxy>/data/caddy/certificates/<issuer>/<domain>/`, for Let's Encrypt
    and ZeroSSL, and the `wildcard_.<parent>` folder. Coolify sends the
    certificate that expires last and is valid for at least one more day.
  - The issuer Node stores it with `ingress.certificate.import.v1` (decision
    0005). It refuses a certificate when the key does not match, the
    certificate is not valid for the domain now, or its chain does not verify
    against its roots (so a `tls internal` certificate of Caddy is refused).
    A stored certificate that expires later stays.
  - The issuer renews the copy like its own certificate once the domain
    resolves to an ingress Node. The move log tells the user to change DNS at
    least 30 days before the copy expires. When DNS still points to the v4
    server then, the certificate expires.
  - Without HTTPS in the cluster, a certificate issuer with the capability, or
    a Coolify proxy on the v4 server, nothing is copied, and the move log
    says why.
- **Client address (built).** Traefik and Caddy add the client address to
  `X-Forwarded-For`. The ingress Caddy trusts the header only from the public
  addresses of v4 servers that have an active forward to the cluster
  (`trusted_proxies`, static list). Coolify sends the list in the ingress
  reconcile (`trusted_forward_ips`) to Nodes with
  `ingress.trusted_forwards.v1`; the IP allow list of a route then also checks
  the forwarded client address. With an older Sentinel the forward works, and
  the workload sees the address of the v4 server.
- **End (built).** The forward ends at **Move back** (before the v4 resource
  starts again, because the forward routes outrank its labels), when the v4
  resource is deleted, also by the automatic delete after 7 days, and when
  every domain resolves only to ingress Node addresses through the DNS
  servers of the instance settings. A scheduled check every 10 minutes ends
  forwards, and starts the forward of each completed move that has none (also
  of moves from before this amendment, while their v4 resource exists). The
  DNS end never comes earlier than 24 hours after the move, because some
  clients keep DNS answers much longer than the TTL. **Stop forwarding** on
  the move ends it earlier, for example to shut down the v4 server. While a
  forward is active, the confirmation of **Stop Proxy** and of the delete of
  the v4 server lists the forwarded domains. The move records the start and the end
  (`forward_started_at`, `forward_ended_at`) and writes both to the move log.
  A domain behind the Cloudflare proxy never resolves to the ingress Nodes, so
  its forward stays until the v4 resource is deleted.
- **Caddy and no proxy (built).** A v4 server with Caddy gets
  `coolify-move-<move uuid>.caddy` in `<proxy>/dynamic/`, which its base
  Caddyfile imports, and Coolify reloads Caddy: one site block for each
  domain with `reverse_proxy https://<ip>`, the domain as `Host` and as
  `tls_server_name`. Caddy redirects HTTP to HTTPS itself. When Caddy rejects
  the file, Coolify removes it. A v4 server without a Coolify proxy gets no
  forward, and the move log says so.
- **Warning before the delete (built).** See the amendment below.

## Amendment (2026-12-16): the delete waits for DNS (built)

A user cannot point DNS to the cluster before the move, because the cluster
resource does not exist yet. So the move does not wait for DNS. The delete of
the v4 resource does, because the delete also ends the forward of the v4
proxy.

- **Confirmation.** The confirmation of **Move to cluster** lists the domains
  whose DNS status (decision 0019) is not **Automatic**: the user must point
  them to the cluster after the move.
- **The delete waits.** While the v4 proxy forwards the domains, Coolify keeps
  the stopped v4 resource after the 7 days, until the forward ends: every
  domain resolves only to the ingress Nodes, or the user clicks **Stop
  forwarding** (the manual confirmation, also for a domain behind the
  Cloudflare proxy). The next hourly run then deletes it. The wait ends 30 days
  after the move (`ClusterMove::MAX_KEEP_DAYS`); then Coolify deletes the v4
  resource, and the forward ends. The API returns the date as `deletes_at`.
- **Notifications.** While the forward runs, the team gets a notification (the
  `Server unreachable` event) when the delete starts to wait, 2 days before the
  delete, and 14 days before the earliest certificate that the move copied
  expires (`certificates_expire_at`, also in the API). The forward checks the
  certificate of the cluster, and the cluster cannot renew it while DNS points
  to the v4 server, so the forward fails at that date. Each notification is
  sent once for a move.

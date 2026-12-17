# Decision 0052: Maintenance mode for cluster applications

**Status: Accepted, built in Coolify; Sentinel behind `ingress.maintenance.v1`**

**Date: 2026-12-14**

## Context

v4 has maintenance mode for an application and a service
(`HasMaintenancePage`). The server proxy shows a maintenance page with status
503 on every domain of the resource, and the containers keep running. A user
can set a custom HTML page; without one, Coolify renders
`resources/views/proxy/maintenance-page.blade.php`. v4 writes the page as a
file on each server, and Traefik or Caddy serves it from a router with a
higher priority than the router of the resource. The page can be 1 MiB
(`Server::PROXY_ERROR_PAGE_MAX_BYTES`).

A cluster application has no server proxy. Each ingress Node runs Caddy
(decision 0005), and Sentinel builds its routes from the route list of
`ingress.reconcile.v1` (decision 0031). The v5 menu showed **Maintenance
Mode** as a disabled item.

## Decision

- **Fields.** `node_workloads` gets the v4 columns: `is_maintenance_enabled`
  (default false) and `maintenance_page` (text, null uses the default page).
  The **Maintenance Mode** page of a cluster application has the look of the
  v4 section: an On or Off badge, an Enable or Disable button with the same
  confirmation, the custom HTML with the shared unsaved-changes bar, and
  **Reset to default**. The API sets them with
  `PATCH /cluster-applications/{uuid}/domains` and returns them with the
  application. `UpdateNodeWorkloadProxyOptions` validates and saves them like
  the proxy options of decision 0031 and queues a network revision. The
  ingress Nodes apply a change without a redeploy.
- **Applications only.** A database has no domain, a preview follows its
  parent application, and a service of a stack belongs to its stack, like the
  maintenance mode of a v4 service. None of them gets the setting.
- **Route fields.** While maintenance mode is on, `BuildNodeClusterIngressRoutes`
  adds two fields to each normal route of the workload, never to a redirect
  route:
  - `maintenance`: true.
  - `maintenance_page`: the custom HTML. Absent or empty uses the default
    page that is embedded in Sentinel, the rendered
    `resources/views/proxy/maintenance-page.blade.php`.
- **Capability gate and refusal.** The fields are sent only when every Node of
  the cluster reports `ingress.maintenance.v1`. An older Sentinel ignores
  them and would serve the application, so:
  - The save refuses to turn maintenance mode on, with a validation error
    that names the Nodes that need a newer Sentinel. The page shows the same
    Nodes and disables the button. Turning it off always works.
  - When a workload is in maintenance mode and the cluster cannot show the
    page (for example after a move to cluster), the route of the workload is left
    out, so its domains do not serve the application.
  - `AssignNodeToCluster` refuses a Node without the capability while an
    application of the cluster is in maintenance mode, like the protected
    options of decision 0031.
- **256 KiB limit.** The page is at most 262144 bytes of UTF-8, which
  Sentinel also checks. The route list carries the page once for each route
  of the workload, and every Node keeps the list in its Corrosion. A 1 MiB
  page on an application with many domains would make each network revision
  large on every Node. A self-contained page with inline CSS and a small
  image fits in 256 KiB.
- **What still works.** Sentinel answers ACME HTTP-01 challenges before the
  maintenance page, so certificates still renew. The IP allow list and basic
  auth of the route still apply before the page. The containers keep running,
  and the health checks, failover, and deploys go on.
- **Move to cluster.** Decision 0041 maps the two v4 columns to the workload.
  A page over 256 KiB, or one that is not UTF-8, falls back to the default
  page, and the move dialog lists it as lost. The maintenance mode of a v4
  service is still lost.

## Options compared

- **Stop the workload.** Simple, but the containers lose their memory state
  and connections, and the start after the maintenance is slow. v4 keeps the
  containers running too.
- **A page file on each Node.** Like v4: Coolify writes the page to each Node,
  and the route names the file. It needs a file command, a cleanup on delete
  and on a move, and a retry for a Node that is offline. The route field
  reaches every Node through the same revision as the route itself.
- **The v4 limit of 1 MiB.** Refused for the size of the route list (see
  above).

## Consequences

- On a cluster with a Node on an older Sentinel, maintenance mode cannot be
  turned on. The user upgrades Sentinel first.
- The custom page is in the route list of each `ingress.reconcile.v1`
  request.
- A preview of an application in maintenance mode still serves the preview.

## Not decided here

- Maintenance mode for a stack.
- A maintenance page for TCP and UDP published ports.
- A schedule that turns maintenance mode on and off.

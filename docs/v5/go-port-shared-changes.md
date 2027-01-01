# Shared v4 files that v5 changed, for the port to Go

v5 (Nodes and clusters) is built in PHP on the branch `v5-progress`. v5.0 is the
Go application of the branch `laravel-go` (decision 0050). The new Node files
are easy to find. The changes that v5 made in shared v4 files are easy to lose.
This list has each of them.

## Summary

The filter gives **250 files** in 86 rows. A file can be in more than one row,
so the file counts in this table have a larger sum. The tables have 82 of the
rows. Four V4 rows about access rules (A5, A7, A8, A9) are not in this file. They
go to `next` and `laravel-go` first.

| Class | Rows | Files | Meaning |
| --- | --- | --- | --- |
| NODE | 56 | 165 | A v4 path needs this hook for Nodes. Port it with v5. |
| V4 | 24 | 47 | A change to v4 that does not need Nodes. It belongs in `next` and `laravel-go`. |
| DROP | 6 | 50 | Go does not need it. The row gives the reason. |

The state of the V4 rows in `laravel-go`:

- **In Go on `v5-progress` (17):** B6, B8, D5, E7, E8, E9, E10, F3, F4, G1, G2,
  G3, G4, G5, K2, K5, M2. Done 2027-01-01. They get to `laravel-go` with v5.
- **In Go (3):** A6, G6, G7. No work is necessary.

## How this list was made

- Compared: `origin/next` at `dd14e15ab3` with `v5-progress` at `77fddf768d`.
  All of `origin/next` is in `v5-progress`.
- Go code: `laravel-go` at `f85fb4cc74`. It has all of the same `origin/next`.
  It has no v5 Node code.
- Go paths start at the root of the `laravel-go` checkout. Each path exists at
  this commit. For new code, the path is the file next to it.
- The Go state comes from reading the code. No tests ran.

The filter keeps each modified file. It also keeps each added file whose path
does not contain `node`, `cluster`, `flux`, or `sentinel`:

```bash
git diff --name-status --no-renames origin/next...HEAD -- \
  app bootstrap routes config docker scripts templates |
  awk -F'\t' '$1 != "A" || tolower($2) !~ /(node|cluster|flux|sentinel)/ {print $2}'
```

The full diff of these directories has 674 files. The other 424 are new Node
files. The 250 files are 221 modified and 29 added files, with +9,708 and -1,257
lines. By directory: `app` 228, `bootstrap` 6, `config` 2, `docker` 4, `routes`
2, `scripts` 5, `templates` 3.

## Rules for the port

- **The Flux process goes away.** The Go application serves the Sentinel
  connections itself (decisions 0047 and 0050). Do not port the s6 service, the
  binary, the internal API, its token, or its callback. Keep the protocol, port
  7443, the certificates, the Node credentials, and the assignment endpoint.
- **The word `node` has two meanings.** In `laravel-go`,
  `backend/internal/live/nodes.go`, the Redis keys `go-workers:nodes`, and
  `scripts/test-laravel-go-nodes` are about Go worker processes, not about v5
  Nodes. Use another name for v5 Nodes, for example `clusternode`.
- **V4 rows can go first.** They do not wait for the Node code.
- **Livewire is not ported.** Go has only the Svelte interface.

## A. Access, tokens, and policies

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| A1 | The access levels and grants also cover clusters, cluster applications, cluster databases, and cluster stacks. A server grant covers the Nodes. A preview or a service of a stack uses the grant of its parent. | `app/Services/Access/{AccessResolver,MemberAccess}.php`<br>`app/Models/Scopes/VisibleThroughAccessGrants.php`<br>`app/Providers/AuthServiceProvider.php`<br>`app/Policies/ScheduledTaskPolicy.php` | `backend/internal/access/{access,grants,permissions}.go`<br>`backend/internal/scopes/resolve.go`<br>`backend/internal/webauth/access.go` | NODE |
| A2 | The scope list of an API token names cluster stacks, cluster applications, and cluster databases. | `app/Actions/ApiToken/ListApiTokenScopes.php` | `backend/handlers/web/security/token_scopes.go`<br>`backend/handlers/web/teams/access.go` | NODE |
| A3 | The middleware `nodes.enabled` closes the cluster pages when Nodes are off. | `app/Http/Kernel.php` | `backend/internal/webauth/request.go`<br>`backend/routes/web/web.go` | NODE |
| A4 | A token with grants can use the cluster application, database, and stack routes of the API. | `app/Http/Middleware/ApiAbility.php` | `backend/internal/access/{access,abilities}.go` | NODE |
| A6 | A user who is not a member of the session team sees no records. `AccessTo` in Go already allows nothing without a membership. | `app/Services/Access/AccessResolver.php` | `backend/internal/webauth/access.go` | V4, in Go |
| A10 | The team vulnerability list limits its access filter to server resources, because the resolver now also knows cluster models. | `app/Services/ImageScan/TeamVulnerabilities.php` | `backend/internal/vulnerabilities/load.go` | NODE |
| A11 | A request cache for the SSO identity of a user. Go reads the user one time for each request. | `app/Models/User.php` | None | DROP |

## B. Instance, team, and shell

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| B1 | Instance settings for Nodes: the on/off switch, `flux_host`, `flux_port`, the signing keys of the Node credentials, and `instance_uuid`. The `Advanced` settings page changes the switch and the address. The internal Flux token goes away with the Flux process (decision 0047). | `app/Models/InstanceSettings.php`<br>`app/Http/Controllers/Web/Settings/AdvancedController.php`<br>`bootstrap/helpers/shared.php`<br>`app/Providers/AppServiceProvider.php` | `backend/handlers/web/settings/advanced.go`<br>`backend/internal/webauth/request.go`<br>`backend/models/instance_settings.go` | NODE |
| B2 | Config values for Nodes: ACME directory and CA file, Sentinel host image and version, builder image, retention times, and Flux addresses. Drop the addresses and the token of the internal Flux API. | `config/constants.php` | `backend/internal/config/{config,settings}.go` | NODE |
| B3 | The first start makes the Node credential keys and the instance UUID. | `app/Console/Commands/Init.php` | `backend/internal/operator/{boot,seed}.go` | NODE |
| B4 | The menu shows `Servers & Clusters`, `Registry Credentials`, and `Cluster trust`, with an experimental mark. New icons: `transfer` and `cluster`. | `app/Support/{Navigation,SecurityLayout,Reicons}.php` | `backend/internal/webshell/nav.go`<br>`backend/internal/webshell/reicons.svg`<br>`backend/handlers/web/security/security.go` | NODE |
| B5 | Breadcrumbs for cluster applications, stacks, and clusters. | `app/Support/ShellBreadcrumbs.php` | `backend/internal/webshell/breadcrumbs.go` | NODE |
| B6 | Each page gets the active deployments of the team as the shared prop `activeDeployments`, so the indicator is correct at first paint. Go has only the endpoint. | `app/Actions/Application/ListActiveDeployments.php`<br>`app/Http/Controllers/Web/ShellController.php`<br>`app/Http/Middleware/HandleInertiaRequests.php` | `backend/handlers/web/account/shell.go`<br>`backend/internal/webshell/shell.go` | V4, in Go on `v5-progress` |
| B7 | The active deployments also include Node operations and Node builds. | `app/Actions/Application/ListActiveDeployments.php` | `backend/handlers/web/account/shell.go` | NODE |
| B8 | The error page has `Go back` and `Dashboard` links (props `previousUrl` and `dashboardUrl`). | `app/Exceptions/Handler.php` | `backend/internal/webauth/render.go` | V4, in Go on `v5-progress` |
| B9 | A team with Nodes or clusters cannot be deleted from the Danger Zone. The purge of a team deletes its Nodes and clusters and revokes the Node credentials after the commit. | `app/Models/Team.php`<br>`app/Http/Controllers/Web/Team/TeamDangerZoneController.php`<br>`app/Actions/Team/DeleteTeamData.php` | `backend/handlers/web/teams/danger.go`<br>`backend/internal/accounts/{delete,purge}.go` | NODE |
| B10 | The `APP_KEY` rotation also rotates the Node Sentinel tokens and fails when one of them fails. | `app/Console/Commands/ReencryptWithAppKey.php` | `backend/internal/operator/appkey.go` | NODE |
| B11 | A restart releases the locks of cluster networks and Sentinel upgrades. Without this, a stale lock blocks the cluster network for 20 minutes. | `app/Console/Commands/CleanupRedis.php` | `backend/internal/cleanup/redis.go` | NODE |

## C. Registry credentials and new shared rules

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| C1 | Team registry credentials for private images on Nodes: page, form, policy, encrypted password, and the check that no workload uses the credential before delete. The page shows only when Nodes are on. | `app/Models/RegistryCredential.php`<br>`app/Policies/RegistryCredentialPolicy.php`<br>`app/Actions/RegistryCredential/{Save,Delete}RegistryCredential.php`<br>`app/Http/Controllers/Web/Security/RegistryCredentialController.php` | New code, next to:<br>`backend/handlers/web/security/integration_tokens.go`<br>`backend/internal/registrylogins/logins.go`<br>`backend/models/integration_token.go` | NODE |
| C2 | Validation rules for Nodes: the private IPv4 range of a cluster, the allowed container capabilities and sysctls, and the CPU architecture names. | `app/Rules/PrivateIpv4Cidr.php`<br>`app/Support/{ContainerIsolation,CpuArchitecture}.php` | New code, next to:<br>`backend/internal/apiwrite/rule_safe_url.go` | NODE |

## D. Remote commands, certificates, and the proxy

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| D1 | SSH, SCP, and the sudo parser accept a Node. A Node has no stored host key check and no host key notice. | `app/Helpers/SshMultiplexingHelper.php`<br>`bootstrap/helpers/{remoteProcess,sudo}.php` | `backend/internal/remote/{command,mux,hostkey,sudo,process,server}.go` | NODE |
| D2 | The SSL helper makes certificates for cluster databases, with a cluster and no server. MongoDB gets one PEM file. The v4 renewal job must skip a certificate without a server. | `app/Helpers/SslHelper.php`<br>`app/Models/SslCertificate.php`<br>`app/Jobs/RegenerateSslCertJob.php` | `backend/internal/dbstart/certs/{generate,store,renew}.go`<br>`backend/models/ssl_certificate.go` | NODE |
| D3 | The move to a cluster copies certificates and keys from the Traefik ACME file. | `app/Services/TraefikAcmeService.php` | `backend/internal/proxy/acme.go` | NODE |
| D4 | The server pages warn when the v4 proxy still forwards the domains of moved resources. The delete dialog of the server names these hosts. | `app/Actions/Server/BuildServerDeleteActions.php`<br>`app/Http/Controllers/Web/Server/ServerDangerController.php`<br>`app/Support/ServerLayout.php` | `backend/handlers/web/servers/{danger,layout}.go` | NODE |
| D5 | The menu item `Resources` of a server uses the icon `layers`. Go uses `projects`. | `app/Support/ServerLayout.php` | `backend/handlers/web/servers/layout.go` | V4, in Go on `v5-progress` |
| D6 | The upgrade script selects a free `FLUX_PORT` when another process uses port 7443. The Go application keeps this port. | `scripts/upgrade.sh` | `scripts/upgrade.sh` | NODE |

## E. Servers

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| E1 | The server list groups the Nodes by cluster and can create a cluster. | `app/Http/Controllers/Web/ServerController.php` | `backend/handlers/web/servers/list.go` | NODE |
| E2 | Compact server status for the cluster map on the dashboard. | `app/Models/Server.php` | `backend/handlers/web/dashboard/dashboard.go` | NODE |
| E3 | Metrics of Nodes and of cluster containers come from the host Sentinel. The time range is 1 to 43200 minutes. | `app/Actions/Server/LoadServerMetrics.php`<br>`app/Traits/HasMetrics.php` | `backend/handlers/web/servers/metrics_data.go`<br>`backend/internal/sentinelmetrics/{fetch,metrics}.go` | NODE |
| E4 | The container log reader accepts a container on a Node. | `app/Actions/Docker/ReadContainerLogs.php` | `backend/internal/containerlogs/containerlogs.go` | NODE |
| E5 | A Sentinel that starts asks `/sentinel/control/assignment` for its control address. | `app/Http/Controllers/Api/SentinelController.php` | `backend/handlers/api/servers/sentinel.go`<br>`backend/routes/api.go` | NODE |
| E6 | A private key that a Node or a cluster application uses counts as in use. | `app/Models/PrivateKey.php` | `backend/internal/privatekeys/privatekeys.go` | NODE |
| E7 | The details card of a server also shows `Hostname`, `Storage`, `Container runtime`, and the Sentinel version. Go shows 8 rows. | `app/Support/ServerDetails.php`<br>`app/Http/Controllers/Web/Server/ServerShowController.php` | `backend/handlers/web/servers/show.go` | V4, in Go on `v5-progress` |
| E8 | The create page has the title `Add Docker server` and a link to the server list. Go has `New Server`. | `app/Http/Controllers/Web/Server/ServerCreateController.php` | `backend/handlers/web/servers/create.go` | V4, in Go on `v5-progress` |
| E9 | The Docker images of a server are sorted by newest first, then by reference. Go keeps the order of Docker. | `app/Actions/Server/ListDockerImages.php` | `backend/handlers/web/serverops/docker_images.go` | V4, in Go on `v5-progress` |
| E10 | The webhook of a reachable or unreachable server has the field `server_type: docker`, so a receiver can tell it from a Node. | `app/Notifications/Server/{Reachable,Unreachable}.php` | `backend/internal/notify/server.go` | V4, in Go on `v5-progress` |

## F. Projects, creation, search, tags, and dashboard

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| F1 | Projects and environments list and count cluster applications and stacks. A project with one of them is not empty. | `app/Actions/Project/{ListEnvironmentResources,ListProjectEnvironments,ListProjects}.php`<br>`app/Models/{Project,Environment}.php`<br>`app/Http/Controllers/Web/Project/EnvironmentResourcesController.php` | `backend/handlers/web/projects/{index,resources,edit}.go`<br>`backend/internal/teamresources/{teamresources,status}.go`<br>`backend/models/{project,environment}.go` | NODE |
| F2 | The create flow can select a cluster or a Node as the target. It tells why a template does not run on a cluster. | `app/Actions/Project/NewResource/{CreateDockerImageApplication,CreatePendingResource}.php`<br>`app/Http/Controllers/Web/Project/ResourceCreateController.php`<br>`app/Http/Controllers/Web/Project/Concerns/AnswersResourceForms.php`<br>`app/Actions/Search/ResourceCreationTargets.php` | `backend/handlers/web/create/{create,application,catalog}.go`<br>`backend/internal/newresource/{pending,servers}.go`<br>`backend/handlers/web/search/targets.go` | NODE |
| F3 | The text of a Dockerfile or a Compose file keeps its spaces and line ends on create. Go trims each text field of a form, and only passwords and `value` are exempt. | `app/Http/Controllers/Web/Project/Concerns/AnswersResourceForms.php` | `backend/internal/websession/input.go`<br>`backend/handlers/web/create/{application,scan}.go` | V4, in Go on `v5-progress` |
| F4 | The branch and repository calls to GitHub encode the owner and the repository in the path. Go joins the names from the form without encoding. | `app/Actions/Project/NewResource/BrowseGitApp.php` | `backend/internal/gitsource/browse.go`<br>`backend/handlers/web/create/git.go` | V4, in Go on `v5-progress` |
| F5 | The search finds clusters, Nodes, cluster applications, and stacks, and can create them. The search cache clears when one changes. | `app/Http/Controllers/Web/SearchController.php`<br>`app/Actions/Search/{BuildCreatableItems,BuildSearchIndex}.php`<br>`app/Traits/ClearsGlobalSearchCache.php` | `backend/handlers/web/search/{items,search}.go` | NODE |
| F6 | A user can star cluster applications and databases, and the menu items of their pages, of stacks, and of Nodes. | `app/Models/Star.php`<br>`app/Http/Controllers/StarredMenuItemsController.php` | `backend/internal/webshell/document.go`<br>`backend/handlers/web/{servers,resources}/layout_actions.go` | NODE |
| F7 | Tags work on cluster applications and stacks: add, count, list, deployments, and redeploy. A redeploy lists the resources that did not start. | `app/Actions/Shared/AddResourceTags.php`<br>`app/Actions/Tag/{ListTags,LoadTagDeployments,RedeployTagResources}.php`<br>`app/Models/Tag.php`<br>`app/Http/Controllers/Web/Tags/TagController.php`<br>`app/Http/Controllers/Web/Resource/Sections/TagsSection.php` | `backend/handlers/web/tags/tags.go`<br>`backend/internal/tags/tags.go`<br>`backend/handlers/web/resources/tags.go` | NODE |
| F8 | The dashboard shows the cluster map, and an attention item for each Node whose Sentinel has a newer release. | `app/Actions/Dashboard/LoadAttentionItems.php`<br>`app/Services/Dashboard/CheckProviders.php`<br>`app/Http/Controllers/Web/Dashboard/DashboardController.php` | `backend/handlers/web/dashboard/{dashboard,checks}.go` | NODE |
| F9 | One timeline has the v4 deployments, the Node operations, and the Node builds. The server filter accepts `node:<uuid>`. | `app/Services/Dashboard/TeamDeployments.php`<br>`app/Http/Controllers/Web/Deployments/DeploymentsController.php` | `backend/handlers/web/dashboard/deployments.go`<br>`backend/handlers/web/deployments/pages.go` | NODE |
| F10 | The logo helper finds the logo of a cluster database. | `bootstrap/helpers/services.php` | `backend/internal/logos/{logos,templates}.go` | NODE |

## G. Application and resource pages

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| G1 | `Ingress options` on the `Domains` page: basic auth, IP allowlist, compression, path prefixes, and certificate resolver move from `General` and `Advanced`. Each has its own save route under `/domains/ingress/`. The section shows only when the application has a domain. | `app/Actions/Application/{FillApplicationGeneralSettings,SaveApplicationAdvancedSettings,SaveApplicationCertificateResolver,SaveApplicationGeneralSettings,SaveApplicationIngressOptions}.php`<br>`app/Http/Controllers/Web/Resource/Sections/{AdvancedSection,ApplicationGeneralSection,DomainsSection}.php`<br>`app/Http/Controllers/Web/Resource/Sections/Domains/IngressOptionsController.php` | `backend/handlers/web/resources/{application_form,application_general,advanced}.go`<br>`backend/handlers/web/domains/domains.go`<br>`backend/routes/web/web.go` | V4, in Go on `v5-progress` |
| G2 | The menu of an application has `Scaling` below `Settings`, subsections below `Domains`, and no `Proxy` below `Advanced`. | `app/Http/Controllers/Web/Resource/ResourceLayout.php` | `backend/handlers/web/resources/layout.go` | V4, in Go on `v5-progress` |
| G3 | A new application gets a random sticky cookie name (`lb_` and 10 characters). An empty name, or the old name `lb` when sticky sessions go on, also gets one. The max age is a number from 60 to 31536000 seconds. `coolify.json` treats a generated name as the default. | `app/Models/Application.php`<br>`app/Actions/Application/SaveApplicationScaling.php`<br>`app/Http/Controllers/Web/Resource/Sections/ScalingSection.php`<br>`app/Services/ProjectConfig/Adapters/ApplicationAdapter.php` | `backend/handlers/web/deployments/scaling.go`<br>`backend/internal/application/{balancer,hooks}.go`<br>`backend/internal/projectconfig/write_resource.go`<br>`backend/handlers/api/applications/update.go` | V4, in Go on `v5-progress` |
| G4 | A user without the update right also sees the connected Git source on the `Source` page. The Svelte page now shows the sources and keys as one list that saves at once. | `app/Http/Controllers/Web/Resource/Sections/SourceSection.php` | `backend/handlers/web/deployments/source.go` | V4, in Go on `v5-progress` |
| G5 | A volume backup form without a volume is not shown. The page links to the storage page. | `app/Actions/VolumeBackup/CreateVolumeBackupSchedule.php`<br>`app/Http/Controllers/Web/Resource/VolumeBackups/VolumeBackupController.php` | `backend/handlers/web/backups/volume.go` | V4, in Go on `v5-progress` |
| G6 | The health check command moved to its own class. The command and the text of the log stay the same. | `app/Support/HealthCheckCommand.php`<br>`app/Jobs/ApplicationDeploymentJob.php` | `backend/internal/deploy/healthcheck.go` | V4, in Go |
| G7 | The watch path rules moved to their own class, with the same results. Node builds use them. | `app/Support/WatchPaths.php`<br>`app/Models/Application.php` | `backend/internal/gitevents/watch.go`<br>`backend/internal/application/hooks.go` | V4, in Go |
| G8 | The resource pages also show cluster applications, databases, stacks, and stack services: page frame, live status, section poll, start and stop, section routes, and breadcrumbs. | `app/Http/Controllers/Web/Resource/{ConfigurationResource,ResourceConfigurationController,ResourceLayout,ResourceLayoutController,ResourceLive,ResourceSections}.php`<br>`app/Http/Controllers/Web/Resource/Sections/{ResourceSection,SectionRoutes}.php`<br>`app/Http/Controllers/Web/Resource/Sections/Concerns/AnswersWithMessage.php` | `backend/handlers/web/resourcepage/{page,resource,owners,answers}.go`<br>`backend/handlers/web/resources/{layout,layout_actions,live,section,frame}.go`<br>`backend/routes/web/web.go` | NODE |
| G9 | The sections `Health check`, `Scheduled tasks`, and `Webhooks` accept a cluster application. | `app/Http/Controllers/Web/Resource/Sections/{HealthCheckSection,ScheduledTasksSection,WebhooksSection}.php` | `backend/handlers/web/resources/healthcheck.go`<br>`backend/handlers/web/tasks/tasks.go`<br>`backend/handlers/web/deployments/webhooks.go` | NODE |
| G10 | `Resource operations` has `Move to cluster` for v4 resources. | `app/Http/Controllers/Web/Resource/Sections/ResourceOperationsSection.php` | `backend/handlers/web/resources/operations.go` | NODE |

## H. Environment variables

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| H1 | A variable can be a secret file with a UID, a GID, and a mode. Its value is always hidden in logs. A cluster application has production and preview variables, each with its own order. | `app/Models/EnvironmentVariable.php`<br>`app/Actions/EnvironmentVariable/{Add,Update}EnvironmentVariable.php`<br>`app/Http/Controllers/Web/Resource/EnvironmentVariables/EnvironmentVariableController.php` | `backend/handlers/web/variables/actions.go`<br>`backend/internal/envvars/{owner,values,hooks}.go`<br>`backend/models/environment_variable.go` | NODE |
| H2 | The variable table works for a cluster resource. It has a query prefix, so one page can have more than one table. | `app/Http/Controllers/Web/Resource/Sections/EnvironmentVariablesSection.php`<br>`app/Support/EnvironmentVariables/ResourceEnvironmentVariableTable.php` | `backend/handlers/web/variables/{show,table}.go` | NODE |
| H3 | `coolify.json` does not manage the secret file fields, and the owner list of a scheduled task has the cluster application. | `app/Services/ProjectConfig/Children/{EnvironmentVariables,ScheduledTasks}.php` | `backend/internal/projectconfig/{write_env,write_children}.go` | NODE |

## I. Backups, tasks, files, and terminal

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| I1 | Database and volume backup schedules have cluster owners. These backups go only to S3 and store a SHA-256 checksum. The scheduler has skip reasons for them. | `app/Jobs/{DatabaseBackupJob,VolumeBackupJob}.php`<br>`app/Models/{ScheduledDatabaseBackup,ScheduledDatabaseBackupExecution,ScheduledVolumeBackup,ScheduledVolumeBackupExecution}.php` | `backend/internal/jobs/backups/{database,volume,resource,manager_schedules}.go`<br>`backend/internal/backupschedules/{schedule,volume}.go`<br>`backend/models/scheduled_database_backup.go` | NODE |
| I2 | Scheduled tasks run in cluster containers. This includes the page, the API, the job, and the delivery after a restart. | `app/Jobs/{ScheduledJobManager,ScheduledTaskJob}.php`<br>`app/Services/ScheduledJobDeliveryService.php`<br>`app/Models/ScheduledTask.php`<br>`app/Actions/ScheduledTask/{Create,Delete,Execute,Update}ScheduledTask.php`<br>`app/Http/Controllers/Api/ScheduledTasksController.php` | `backend/internal/jobs/backups/{manager,task}.go`<br>`backend/internal/schedule/delivery.go`<br>`backend/handlers/api/tasks/{show,write}.go`<br>`backend/handlers/web/tasks/tasks.go` | NODE |
| I3 | The cleanup of orphans must not delete the tasks, backups, and uploads of cluster resources. | `app/Console/Commands/{CleanupStuckedResources,CleanupDatabaseImportUploads}.php` | `backend/internal/cleanup/{stuck,uploads}.go` | NODE |
| I4 | New schedules for Nodes, for example health notifications, the build queue, stale operations, closed previews, Sentinel upgrades, certificate renewal, and the trust bundle. The control certificate and the trust bundle stay without the Flux process. | `app/Console/Kernel.php` | `backend/internal/scheduler/events.go`<br>`backend/internal/jobs/servers/cron.go` | NODE |
| I5 | New queue jobs: Dockerfile build, Railpack build, and the delete of the v4 resources after a move to a cluster. | `app/Jobs/{DeployDockerfileWorkloadJob,DeployRailpackWorkloadJob,PurgeMovedV4ResourcesJob}.php` | New code, next to:<br>`backend/internal/jobs/deploy/`<br>`backend/internal/deployqueue/` | NODE |
| I6 | The file browser works in cluster containers through Sentinel. A write is at most 40 KB, and a download at most 512 KB. | `app/Services/{ContainerFilesystemService,ResourceFileBrowser}.php`<br>`app/Http/Controllers/Web/Resource/FileBrowserController.php` | `backend/internal/containerfiles/{browser,filesystem,upload}.go`<br>`backend/handlers/web/files/files.go` | NODE |
| I7 | The terminal opens a shell on a Node and in a cluster container through its Sentinel connection. In PHP the terminal server calls Flux. In Go the terminal server uses the connection directly. | `app/Actions/Terminal/{IssueTerminalSession,ListTerminalContainers}.php`<br>`app/Services/TerminalSessionService.php`<br>`app/Http/Controllers/Web/Terminal/ContainerTerminalController.php`<br>`docker/coolify-terminal/terminal-server.js` | `backend/handlers/web/terminal/{connect,pages,session}.go`<br>`backend/internal/terminalapi/terminalapi.go`<br>`backend/internal/terminalserver/{server,command}.go` | NODE |

## J. DNS and domains

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| J1 | The domain conflict check finds conflicts between v4 domains and cluster domains, in both directions. | `bootstrap/helpers/domains.php` | `backend/internal/domains/{conflicts,resource}.go` | NODE |
| J2 | Managed DNS records can point to more than one Node. The cleanup, the Node addresses, and the checks know clusters. The check also finds the DNS provider of a domain from its name servers. | `app/Services/Dns/{DnsRecord,DnsRecordManager,DnsResolver,DomainDnsStatusDetector,ManagedDnsRecordCleanup,ServerDnsAddresses}.php`<br>`app/Services/Dns/Providers/{CloudflareDnsApi,DigitalOceanDnsApi,DnsProviderApi,HetznerDnsApi}.php`<br>`app/Enums/DomainDnsStatus.php` | `backend/internal/dns/{manager,cleanup,provider,cloudflare,digitalocean,hetzner,address,check,domain_check}.go` | NODE |

## K. Webhooks, deploy API, MCP, and Git sources

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| K1 | Git webhooks also start builds and previews of cluster applications and stacks. | `app/Http/Controllers/Webhook/{Bitbucket,Gitea,Github,Gitlab}.php`<br>`app/Http/Controllers/Webhook/Bitbucket/{BitbucketCloudWebhookVariant,BitbucketDataCenterWebhookVariant,BitbucketWebhookContext}.php`<br>`app/Http/Controllers/Webhook/Concerns/{MatchesManualWebhookApplications,ValidatesPreviewDeploymentRepository}.php`<br>`app/Support/PullRequestWebhook.php` | `backend/handlers/webhooks/{bitbucket,gitea,github,gitlab,push,repository}.go` | NODE |
| K2 | A manual webhook with a pull request action that Coolify does not use answers `Nothing to do. Action ... is not supported.` Go gives the general answer. | `app/Http/Controllers/Webhook/{Bitbucket,Gitea,Github,Gitlab}.php` | `backend/handlers/webhooks/{bitbucket,gitea,github,gitlab}.go` | V4, in Go on `v5-progress` |
| K3 | `/deploy` and the MCP resource list accept cluster applications and stacks, by UUID and by tag. The OpenAPI file has their schemas. | `app/Http/Controllers/Api/{DeployController,OpenApi}.php`<br>`app/Mcp/Tools/ListResources.php` | `backend/handlers/api/deployments/deploy.go`<br>`backend/internal/deployresource`<br>`backend/internal/mcp/lists.go`<br>`openapi.yaml` | NODE |
| K4 | A Git source that a cluster application or a stack uses counts as in use and cannot be deleted. | `app/Models/{GithubApp,GitlabApp,GiteaApp}.php` | `backend/handlers/web/sources/sources.go`<br>`backend/handlers/api/credentials/git_sources.go` | NODE |
| K5 | The allowed groups of a GitLab source also match with a `/` before or after the name. Go removes only the spaces. | `bootstrap/helpers/gitlab.php`<br>`app/Models/GitlabApp.php` | `backend/internal/gitsource/browse.go` | V4, in Go on `v5-progress` |

## L. Notifications and server transfer

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| L1 | Status and certificate notifications accept a cluster resource. Telegram sends the Node and cluster network notifications to the topics of the server notifications. | `app/Notifications/Application/StatusChanged.php`<br>`app/Notifications/SslExpirationNotification.php`<br>`app/Notifications/Channels/TelegramChannel.php` | `backend/internal/notify/{application,server,dispatch,recipients}.go` | NODE |
| L2 | The transfer coverage list has a decision for each Node model and each new column. | `app/Services/ServerTransfer/ServerTransferCoverage.php` | `backend/internal/servertransfer/decisions.go`<br>`backend/internal/servertransfer/decisions.json` | NODE |

## M. Routes, images, templates, and development tools

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| M1 | Routes for the cluster pages, the cluster API, and the redirects of old cluster links. The host terminal route also accepts Node addresses. | `routes/{web,api}.php` | `backend/routes/web/web.go`<br>`backend/routes/api.go` | NODE |
| M2 | The WireGuard Easy template uses the capability `NET_RAW` in place of `SYS_MODULE`. The JSON files are generated from the template. | `templates/compose/wireguard-easy.yaml`<br>`templates/{service-templates,service-templates-latest}.json` | `templates/compose/wireguard-easy.yaml`<br>`templates/service-templates.json`<br>`templates/service-templates-latest.json` | V4, in Go on `v5-progress` |
| M3 | The production and development images have the Flux binary and its s6 service. Decision 0047 removes the process. Keep only the published port 7443 in the image and Compose files. | `docker/{production,development}/Dockerfile` | `docker/production/Dockerfile` | DROP |
| M4 | Development tools of the PHP stack: QEMU VMs, the ingress target, the test ACME server, the SSH test host, and the visual comparison. laravel-go has its own scripts. Bring one over only when a Go developer needs it. | `app/Actions/Development/{ConfigureDevelopmentQemuHost,ManageDevelopmentQemuVm,SeedDevelopmentQemuServer,StartDevelopmentQemuVm}.php`<br>`app/Console/Commands/{Dev,ManageDevelopmentQemuVmCommand}.php`<br>`app/Support/DevelopmentIngressTarget.php`<br>`config/development-qemu.php`<br>`docker/testing-host/Dockerfile`<br>`scripts/{dev,dev-pebble,dev-stack,ui-parity}` | None | DROP |

## N. Livewire components

| ID | What v5 changed | PHP files | Go location | Class |
| --- | --- | --- | --- | --- |
| N1 | Home, search, servers, tags, settings, and security. The Svelte controllers in the other tables have the same behavior. | `app/Livewire/{Dashboard,GlobalSearch}.php`<br>`app/Livewire/Dashboard/NeedsAttention.php`<br>`app/Livewire/Server/{Index,Navbar}.php`<br>`app/Livewire/Tags/Show.php`<br>`app/Livewire/Settings/Advanced.php`<br>`app/Livewire/Security/{RegistryCredentialForm,RegistryCredentials}.php` | None | DROP |
| N2 | Application pages and the create flow. See tables F and G. | `app/Livewire/Project/Application/{Advanced,General,IngressOptions,Scaling,Source}.php`<br>`app/Livewire/Project/Application/Backup/Index.php`<br>`app/Livewire/Project/New/{DockerImage,Select}.php`<br>`app/Livewire/Project/Resource/{Create,Index}.php` | None | DROP |
| N3 | Shared resource pages. See tables G, H, and I. | `app/Livewire/Project/Shared/{ConfigurationChecker,Danger,ExecuteContainerCommand,FileBrowser,GetLogs,Tags,Terminal,Webhooks}.php`<br>`app/Livewire/Project/Shared/EnvironmentVariable/{Add,All,Show}.php`<br>`app/Livewire/Project/Shared/ScheduledTask/{Add,All,Executions,Show}.php` | None | DROP |

## Not in the filter

These parts of the v5 diff are outside this list. The port must also bring them
over:

- **Migrations.** `database/` has 103 changed files. These new migrations change
  or serve shared code: `add_instance_uuid_to_instance_settings_table`,
  `create_registry_credentials_table`,
  `add_sha256_to_scheduled_database_backup_executions_table`,
  `add_secret_file_owner_to_environment_variables`, and
  `add_deploy_notification_markers`.
- **Svelte.** `resources/js` has 133 new and 64 modified files. Go uses the same
  pages, so port each V4 row together with its Svelte part.
- **V4 fixes only in Svelte.** The change files name three: capitalized tag
  names in the resource filter, the disabled `Update variable` button after a
  change of only `Value type`, and the shortened names in the top bar when
  `Changes pending` shows.
- **Other files.** `docker-compose*.yml`, `upstream.json`,
  `resources/css/app.css`, `e2e/`, `docs/`, `.changes/`, and `tests/`.

## Items to check

- **M3:** check if the image needs a label or an `EXPOSE` line for port 7443.
- **Table N:** the Livewire classes were read, but not the Blade views. No
  behavior was found that only Livewire has. Check the changed Blade views
  before the PHP code is deleted.
- **M4:** the development files were read only in part, because Go does not use
  them.

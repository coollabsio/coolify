# Coolify backend migration to Laravel for Go

Audit date 2026-12-23 · [Coolify baseline](https://github.com/coollabsio/coolify/commit/312a6c63a6181dc2e17221d86d9355670be196c4) · [Laravel for Go v0.5.0](https://github.com/laravel/go-framework/tree/v0.5.0) · [REST inventory](laravel-go-api.csv)

## Pilot status

The [development pilot](../backend/README.md) implements the four Phase 1 reads, including both health paths. Run `scripts/test-laravel-go` to compare them against PHP. Phase 2 adds an [opt-in project update](../backend/README.md#opt-in-to-project-updates), environment lists, tags, team metadata and per-server application, database and service summaries. The comparison checks HTTP responses and durable changes. Set COOLIFY_TEST_CLI for the real CLI check. The [extended pilot](../backend/README.md#extended-api-and-job-checks) adds resource reads and isolated project and environment mutations. PHP serves public requests and runs live jobs.

The opt-in Go router registers **124 of 391** method and path pairs. These include 15 old GET controls that direct clients to POST. A registration only shows that the router can dispatch the request. The comparison fixtures establish which cases have the same behavior as PHP.

| Method | Registered | PHP inventory | Remaining |
| --- | ---: | ---: | ---: |
| GET | 118 | 161 | 43 |
| POST | 2 | 132 | 130 |
| PATCH | 2 | 52 | 50 |
| DELETE | 2 | 42 | 40 |
| PUT | 0 | 4 | 4 |
| Total | 124 | 391 | 267 |

The [isolated job worker](../backend/cmd/jobs/README.md) has handlers for **49 of 95** PHP job classes. It uses synthetic records and captures effects. The 46 remaining classes include provisioning, transfers, proxy operations, scheduled task execution and server updates. All live jobs still run through PHP. Check both inventories from the repository root with this command.

```bash
(cd backend && go test -v -count=1 -run '^(TestRouteInventory|TestJobRegistryCoverage)$' . ./cmd/jobs)
```

The audit below describes the original baseline. Public ownership remains unchanged. The isolated comparison enables shared Redis counters, token usage, authentication audits and PHP notification dispatch. The [benchmark](laravel-go-benchmark.md) measures successful reads and opt-in audited writes with those settings. Validate denial costs and deployment configuration before any traffic change.

### What runs in each phase

| Phase | Verified scope | Work that still depends on PHP or needs verification |
| --- | --- | --- |
| 0–1 | PostgreSQL, Redis and CLI comparisons for the pilot reads | Public routing, the schema, token issuance and failure delivery |
| 2 | Scoped reads, project and environment writes with encrypted audit history and cache checks | Other writes, remaining reads and live integrations |
| 3 | The mixed image uses Go for the Svelte project list's resource counts and host names. PHP can fall back to its own reader. | Login, sessions, policies, links, Inertia, other pages and Classic |
| 4 | Isolated PostgreSQL queue, synthetic jobs, captured token notifications and private deployment events | Production workers, provider integrations, realtime delivery and recovery |
| 5 | Storage comparisons for 411 Compose templates and 31 reference stages. Full transcript comparisons for 47 database starts across eight engines and 40 application deployments across six build packs. | Full Compose parsing, execution over SSH, backup, restore, transfers and interruption recovery |
| 6 | Optional mixed image, private read API and [VM test](upgrade-test.md#test-the-laravel-go-pilot-and-recover-the-php-image) | ARM64 runtime, cloud workers, upgrades between mixed releases, update button, backups and PHP retirement |

The [Go deployment planner](../backend/internal/deployment/deployment.go) selects the plan from the fixture inputs and compares the complete transcript, including failures. Coverage is limited to the tested options. Examples include single-service Compose, public HTTPS Git and Node Nixpacks. The fake transport cannot verify SSH, certificate issuance, remote Docker behavior or recovery from a network failure. Use the existing PHP engine for live work.

The phase numbers describe dependencies. Work on a later phase does not establish that an earlier phase passed its exit criteria. The default image and public API remain on PHP.

### Disposable upgrade evidence

On 2026-12-23 the AMD64 VM upgraded from 4.7.13 to [the mixed image](https://github.com/coollabsio/coolify/commit/79f1a44a4f18f199a14d2198e27fe8debec5387d). The test kept the original Nginx container running during the upgrade, used the original API token for a private Go project read, and verified Go summaries on initial and Inertia requests. It then replaced the application with the PHP image from the same revision and checked that both Go executables were absent. Both images passed migration, saved data, team membership, Classic and Svelte, redeployment and reboot checks. PHP ran the actual deployments. The rollback kept the upgraded schema. A separate [Playwright journey](../e2e/ui/project-summaries.spec.ts) passed on both images with two teams. It checked the project list, resource totals, server name, environment link and Back navigation. The mixed run required the Go response header.

## Decision

**Proceed with a development-only pilot. Keep PHP in charge of production.** Start by proving that Go can read the existing database and return exactly the projects an existing API user may see. A fast response with the wrong projects is a failed migration.

Use the official Go framework for HTTP, validation, database access and, later, Inertia. Put Coolify's rules and server operations in ordinary Go packages. Use the existing Svelte application, PostgreSQL schema and external API. Do not fork the framework. Evaluate replacing a custom adapter only when an upstream release passes the same tests and reduces maintenance.

The biggest findings change the order of work.

1. **Test ID zero first.** [Go model writes](https://github.com/laravel/go-framework/blob/v0.5.0/model/write.go) omit a zero primary key on create and reject it on Save and Update. [Relationship checks](https://github.com/laravel/go-framework/blob/v0.5.0/model/associate.go) also treat a zero key as absent in some paths. Coolify uses zero for real rows. Use explicit parameterized queries for affected paths. Never renumber these rows.
2. **Prove authorization before routing traffic.** A team condition alone cannot reproduce [the global visibility scope](../app/Models/Scopes/VisibleThroughAccessGrants.php). Member grants and token grants both constrain results. Go has guards and policies but the application must implement this contract.
3. **Prove the exit from PHP early.** Classic requires Livewire. Go's [bundled Reverb server](https://github.com/laravel/go-framework/blob/v0.5.0/docs/websockets.md) is documented for local development. A self-hosted realtime service and a decision about Classic are prerequisites for removing PHP. Neither blocks an API pilot.
4. **Never send a write to both backends.** [The v0.5.0 upgrade guide](https://github.com/laravel/go-framework/blob/v0.5.0/docs/upgrade.md) documents one retry on lost connections outside transactions, including writes. A successful commit followed by a lost response must not create another deployment, invoice, notification or resource.

## Evidence and limits

This is a static inventory, source review and design proposal. No Go application, database migration, benchmark or live interoperability test ran. Counts describe the pinned Git tree. Framework support means a documented primitive or source implementation exists. Compatibility with Coolify remains a test requirement. A gap means no equivalent was established in the pinned core. Third-party packages may exist.

[composer.lock](../composer.lock) resolves Laravel 12.77, Sanctum 4.5, Fortify 1.44, Horizon 5.52, Reverb 1.14, Livewire 3.8, Inertia Laravel 3.8 and Laravel MCP 1.2. The [frontend](../package.json) uses Svelte 5 and Inertia 3. The [official Go starter](https://github.com/laravel/go/blob/v0.5.0/go.mod) pins go.laravel.com v0.5.0 and requires Go 1.27. The local toolchain is 1.27.3. Pin both in CI. Review each release separately. Recent changes include relationship method renames, validation context, notification signatures and IPv6 rate-limit grouping.

The [archived v5 plan](v5/production-activation-checklist.md) is historical. This proposal assumes the current SSH and Docker architecture. It requires no Flux, coold or replacement agent on customer machines.

### Size and coverage

| Surface | Tracked files or declarations | What must survive |
| --- | --- | --- |
| Application | 1,919 PHP files under app, including 433 actions, 207 service files, 76 support files, 45 traits. Another 23 helper files under bootstrap/helpers | Follow each entry point through helpers, traits, model hooks and remote effects. A controller count understates the work. |
| Data | 89 model-directory files, 579 PHP migrations | Existing installations, empty installs, transfers, old rows, identifiers, encrypted values and migration history |
| HTTP | 63 API and 150 web controller-directory files, 35 middleware files, 29 policy files, 18 rules | Status, headers, body, validation, error precedence, tenant visibility and audit trail |
| UI | 312 Livewire PHP files and 473 Svelte files | Both UI modes, shared assets and navigation during transition |
| Async | 95 job files, 31 event files, 5 listener files, 66 notification files, 46 command files | Retry timing, locking, schedule ownership, progress, failure reporting and operator controls |
| Additional clients | 97 MCP PHP files including 86 tool files, 12 webhook method declarations | CLI and SDK clients, inbound providers, MCP, Sentinel and terminal clients |
| Tests | 5 API, 4 UI and 1 visual Playwright spec files | Good starting coverage. Many contracts still exist only in PHP tests. |

Counts use tracked PHP files recursively in the named directories, Svelte files under resources/js and spec.ts files under e2e. The categories overlap. Recount at each migration boundary.

### API reconciliation

[The CSV](laravel-go-api.csv) maps each explicit controller method and path in [routes/api.php](../routes/api.php) to its handler, source line, literal OpenAPI match, initial owner and first review group. The line numbers refer to the baseline. This is a starting inventory, not permission to route a group in bulk.

- 391 unique pairs. The scan applies the API prefix and v1 groups, expands the GET and POST match, and excludes implicit HEAD, OPTIONS and the final wildcard. Preserve the wildcard JSON 404 and framework method handling separately.
- [OpenAPI JSON](../openapi.json) and [YAML](../openapi.yaml) agree on 269 path templates and 373 operations. 372 pairs match literally. One additional documented PATCH for applications uses the generic resource_type secret-manager route. Test the concrete path and each permitted resource type. Do not register a duplicate handler.
- Of 19 route-only pairs, 15 use [post_required](../app/Http/Controllers/Api/OtherController.php) after middleware and must keep 405 with Allow set to POST. The others are GET /api/health, POST /api/feedback, GET /api/v1/teams/current and POST /api/v1/sentinel/push. A missing spec entry does not imply a dead route.
- Applications, services, databases and servers account for 236 pairs. Split each into reads, local mutations and remote operations. Review side effects even on GET. The remaining groups include projects, environments, configuration, tags, identities, providers, notifications, storage, deployment and instance controls.
- [Web routes](../routes/web.php) contain 502 lines with direct HTTP method declarations including session-backed canvas API calls. Shared controllers do not imply shared authentication. Keep these, [webhooks](../routes/webhooks.php), [broadcast channels](../routes/channels.php), [MCP](../routes/ai.php), package routes and command entry points separate.
- Before moving a route, compare the effective route list on a booted PHP instance with the inventory. Include middleware order, aliases, named URLs and conditional registration. Record the test and active owner for each migrated pair. Check [known schema differences](../e2e/openapi-known-mismatches.json), including nullable project descriptions. Do not add exceptions just to pass the comparison.

## Capability audit

**Use** means start with the framework. **Adapt** means use its primitives and port Coolify behavior. **Keep** means PHP or the existing process remains authoritative until the listed proof exists. **Native** means use a focused Go implementation or maintained library with independent contract tests.

| Area and evidence in Laravel Go | Decision for Coolify | Required proof |
| --- | --- | --- |
| [Router](https://github.com/laravel/go-framework/blob/v0.5.0/docs/routing.md), middleware, JSON, streams, [validation](https://github.com/laravel/go-framework/blob/v0.5.0/docs/validation.md) | Use. Port rules, input trimming exceptions, body limits, localization and error mapping. Keep the existing OpenAPI files as public contracts. | Exact 201/204/4xx, validation keys, null vs omitted, arrays, pagination, content type, downloads, redirects and method errors |
| [PostgreSQL and SQLite](https://github.com/laravel/go-framework/blob/v0.5.0/docs/database.md), transactions, [models](https://github.com/laravel/go-framework/blob/v0.5.0/docs/models.md), relations and hooks | Adapt. Prefer narrow projections and explicit SQL where ORM defaults change behavior. Port CUID2 generation, casts, polymorphic names, soft deletes, timestamps, observers and cache invalidation. | Zero and nonzero primary and foreign keys, false vs NULL, JSON, default values, sequence position, concurrent updates, round-trip through PHP |
| [Migrations](https://github.com/laravel/go-framework/blob/v0.5.0/docs/migrations.md) and seeders | Keep PHP as sole schema owner. Go cannot execute the PHP history directly. Design a verified baseline plus an upgrade bridge before retiring it. | Clean install, upgrade from every supported starting version, skip-version upgrade and old image reading expanded schema |
| [Request guards](https://github.com/laravel/go-framework/blob/v0.5.0/docs/authentication.md), [policies](https://github.com/laravel/go-framework/blob/v0.5.0/docs/authorization.md), [rate limits](https://github.com/laravel/go-framework/blob/v0.5.0/docs/rate-limiting.md) | Adapt. Reproduce Sanctum, token scopes, policy decisions, trusted client IP, API switches and audit effects. Keep token issuance and OIDC exchange in PHP initially. | Existing token corpus, denied requests, root team, revocation, per-resource filtering, sensitive-field masks, IP limits and 429 headers |
| [Sessions](https://github.com/laravel/go-framework/blob/v0.5.0/session/session.go), cookies, CSRF, password resets and [social login](https://github.com/laravel/go-framework/blob/v0.5.0/docs/social-login.md) | Keep PHP web auth. Go session payloads use JSON. Cookie interoperability alone cannot prove session compatibility. Built-in Google, GitHub and Microsoft support covers only part of Coolify's providers. | Login, logout, remember-me, password confirmation, recovery, forced reset, two-factor enforcement, passkeys, invitations, blocked users, custom OIDC and provider callbacks |
| [Encryption](https://github.com/laravel/go-framework/blob/v0.5.0/crypt/fixtures_test.go) and [hashing](https://github.com/laravel/go-framework/blob/v0.5.0/docs/hashing.md) | Adapt. Framework fixtures cover Laravel Classic ciphertext, cookies and previous keys. Test actual casts, string vs serialized values and key rotation separately. Use established libraries. | Synthetic PHP-to-Go and Go-to-PHP fixtures for each stored type, old keys, wrong-key rejection and unchanged raw bytes on unrelated saves |
| [Inertia](https://github.com/laravel/go-framework/blob/v0.5.0/docs/inertia.md), Vite and templates | Adapt for Svelte. Retain the single asset build and manifest. Keep Livewire, Blade components, uploads and Classic routes in PHP. | Initial HTML, partial reloads, deferred props, flash, validation, redirects, asset version changes, prefetch, navigation and switching both directions |
| [Cache](https://github.com/laravel/go-framework/blob/v0.5.0/docs/cache.md), Redis, events and request [context](https://github.com/laravel/go-framework/blob/v0.5.0/docs/lifecycle.md) | Adapt. Separate serialized values by namespace. Explicitly coordinate invalidation, locks and limits. Scope identity, locale and grants to each request or job. | Concurrent requests from different teams in one process, changed grants, stale cache, lock expiry and cold restart |
| [Queues](https://github.com/laravel/go-framework/blob/v0.5.0/docs/queues.md), chains, batches, workflows and [scheduling](https://github.com/laravel/go-framework/blob/v0.5.0/docs/scheduling.md) | Keep Horizon initially. The [Go job envelope](https://github.com/laravel/go-framework/blob/v0.5.0/queue/payload.go) is distinct. Use separate queues and worker pools. No Horizon operational parity established. | Job uniqueness, delays, timeout, cancellation, retry, failed jobs, after-commit behavior, drain, worker metrics and exactly one scheduler owner per task |
| [Broadcasting](https://github.com/laravel/go-framework/blob/v0.5.0/docs/broadcasting.md) and WebSockets | Adapt publisher against current Reverb first. Keep PHP channel authorization and the separate [Node terminal](../docker/coolify-terminal/terminal-server.js). | Echo event names, payloads, private subscriptions, reconnect, channel revocation, terminal resize, idle timeout and disconnect |
| [Mail](https://github.com/laravel/go-framework/blob/v0.5.0/docs/mail.md), [notifications](https://github.com/laravel/go-framework/blob/v0.5.0/docs/notifications.md), Slack and HTTP client | Adapt. Port SMTP and Resend settings, recipient filtering, preferences, templates, Discord, Telegram, Gotify, ntfy, Pushover and custom webhooks. | Per-team delivery, redaction, ordering, retry limits, one send per intended delivery and correct links |
| [Filesystems](https://github.com/laravel/go-framework/blob/v0.5.0/docs/filesystem.md), local and S3 | Adapt. Native implementations for SFTP, FTPS, WebDAV, rclone, chunked uploads, archives and streamed downloads as required. | Ownership, confined paths, signed links, interrupted streams, cleanup, large files and restore integrity |
| [Processes](https://github.com/laravel/go-framework/blob/v0.5.0/docs/processes.md), HTTP, tasks and workflows | Native for SSH, command construction, Compose semantics, Docker and deployment state. Start with current remote commands. Switching to a Docker API is a separate decision. | Match recorded command order, complete files and errors for root and non-root. Run isolated real deployments before any rollout. |
| [Console](https://github.com/laravel/go-framework/blob/v0.5.0/docs/console.md), logging, tracing and testing | Adapt Artisan entry points, structured logs, metrics, request IDs, operator commands and health. Keep current install and recovery commands working. | Exit codes, help, unattended operation, graceful stop and no secrets in logs or traces |
| MCP, Stripe, Git providers, cloud SDKs, Sentinel, audit logging, server transfer | Keep existing integrations. Core AI tooling does not establish a replacement for the MCP server. Use provider libraries or native Go behind the existing domain contracts. | Provider-specific fixtures, replay and rate-limit behavior, compatible protocols, billing state and transfer round trips |

## Rollout design

Start with two independently addressable backends in development. Put the starter under backend/ with its own Go module. Leave the existing frontend at the repository root. Start Go only when explicitly selected in [the multi-instance environment](../docker-compose.dev-multi.yml). Use the existing branch-specific network and service discovery. No fixed public port, second asset pipeline, customer install change or production request mirroring.

| Shared resource | During the pilot | Transfer of ownership |
| --- | --- | --- |
| HTTP | Public traffic stays on PHP. The test runner calls each backend directly with synthetic fixtures. | Route an exact method and path at the existing ingress only after review. Keep an explicit PHP default. Route an entire browser session consistently. |
| PostgreSQL | PHP migrates and seeds. Go uses a limited read-only role against synthetic data. Give write tests their own disposable database. | Grant only the writes required for an approved slice. Keep one schema writer and additive changes throughout the rollback window. |
| Identity | PHP issues tokens and owns web sessions. Go validates existing test credentials independently. | Treat usage timestamps, limits, audit entries and revocation as observable effects. A read-only Go process cannot claim full parity until those effects have an owner. |
| Redis | Separate cache and queue prefixes. Never consume a PHP job in Go. | Define shared limit and lock semantics before mixed traffic. Move each producer and consumer pair together or use an explicit versioned message with a durable ID. |
| Files, hosts and providers | Use generated fixtures, fake transports and disposable hosts. Keep production credentials and customer backups out of CI. | Assign one writer per host operation, provider event or backup. Reconcile interrupted work before reassignment. |
| Delivery | Existing PHP image, Reverb, scheduler, Horizon and Node terminal remain the default. | Verify mixed-version startup, shutdown and rollback on both image architectures before changing defaults. |

## Ordered work and exit criteria

### 0. Prove the data model and comparison harness

First PR. No production routing. This is the lowest-cost point to stop.

1. Pin the [starter](https://github.com/laravel/go/tree/v0.5.0) and framework in backend/. Strip demo routes, demo tables and automatic migrations. Add an internal liveness endpoint distinct from Coolify readiness. Add a dedicated Go CI job. Verify Go 1.27 builds for linux/amd64 and linux/arm64. Check native dependencies before choosing the runtime image.
2. Seed a disposable PostgreSQL 15 installation through PHP. Include the root team, localhost, instance settings, instance Postgres, local Docker destination and seeded account and GitHub defaults from [the instance ID rules](../AGENTS.md). Include regular rows, references to zero, missing nullable references and two teams with overlapping roles. Compare PHP and Go reads. Prove a missing ID cannot select localhost.
3. In a separate writable test database prove an explicit update of a zero-ID record, a relationship through zero, an ordinary insert and a rollback. Read back through PHP. Verify no sequence change for the zero-ID operation, no extra row and no lost false or null values. Reproduce the ORM limitation with the pinned release before choosing the narrowest alternative. Use parameterized queries with explicit predicates for affected cases.
4. Extend [the Playwright harness](../e2e/fixtures.ts) to separate setup from the backend under test. Today [project tests](../e2e/api/projects.spec.ts) mix writes and reads. Seed through PHP once, then run the same read assertions against each origin. Keep authentication, fixture creation and cleanup out of Go until intentionally migrated. Compare response status, relevant headers, shape, types, nulls, error bodies and ordering where promised. Normalize only identified volatile values. Prove the comparison catches a deliberately changed field and a wrong-team result.
5. Measure the PHP baseline and Go candidate on the same fixtures, hardware, concurrency and pool limits. Record p50/p95/p99, errors, throughput, SQL count, pool waits, CPU, peak RSS, idle memory, image size and cold start. Include the combined footprint of PHP plus Go. Set acceptance budgets from the baseline before a rollout.

**Exit** when both architectures build, the database cases pass on PostgreSQL, the comparison catches intentional differences, and disabling Go returns the existing development setup unchanged. SQLite can provide fast checks. It cannot certify PostgreSQL behavior.

### 1. Prove four read contracts

Second PR for readiness and authentication. Third PR for project visibility. Keep these tests in CI even if performance gains are small.

| Order | Target | Proof against PHP |
| --- | --- | --- |
| 1 | GET /api/health and /api/v1/health | [OtherController](../app/Http/Controllers/Api/OtherController.php) returns 200 OK or 503 with the migration message. Test disabled migrations, absent migration repository, outstanding files, completion and the current exception path. Compare against a manifest generated from the same PHP migration paths at build time or retain PHP readiness. Never report Go liveness as upgrade completion. |
| 2 | GET /api/v1/version | Exact configured text and content type. Test unauthenticated, paused, expired, rotated, revoked, missing membership, wrong ability, disabled API, cloud mode, IP and rate limits. Include the root team. Compare the order of denials and usage bookkeeping. |
| 3 | GET /api/v1/projects | Match [the list projection](../app/Http/Controllers/Api/ProjectController.php), empty list, nullable description, identifiers and grant filtering. A deploy-only token cannot read. Test a member who owns another team and a token narrower than its user. |
| 4 | GET /api/v1/projects/{uuid} | Check visibility before view authorization. Compare nested environments and field filtering. Unknown and inaccessible records must follow the existing 404 or policy response. Include child-only grants, revoked access, deleted records and concurrent requests for different teams. |

Use [the Sanctum registration](../app/Providers/AppServiceProvider.php), [token model](../app/Models/PersonalAccessToken.php), [membership check](../app/Http/Middleware/EnsureTokenBelongsToCurrentTeamMember.php), [API switch](../app/Http/Middleware/ApiAllowed.php), [abilities](../app/Http/Middleware/ApiAbility.php), [sensitive data rules](../app/Http/Middleware/ApiSensitiveData.php), [access resolver](../app/Services/Access/AccessResolver.php) and [response helpers](../bootstrap/helpers/api.php) as the behavioral references. Follow [client_ip](../bootstrap/helpers/auth.php) for limits and logging. Preserve the separate MCP enable rules and the session-backed canvas path. Do not accept client-supplied identity headers as a substitute for these checks.

**Exit** requires zero unexplained differences, including errors and authorization. Run alternating and simultaneous requests in one long-lived Go process and run the Go race detector. No cached user, team, locale or access layer may cross a request. Keep PHP authoritative if any side effect is unimplemented.

### 2. First mutation and wider REST coverage

Choose PATCH /api/v1/projects/{uuid} first. It changes local metadata and has a useful nonstandard contract. [The PHP handler](../app/Http/Controllers/Api/ProjectController.php) accepts name and description, rejects extra fields with 422, authorizes update and returns **201**. Preserve the response and test explicit null vs omitted, invalid names, unchanged reads after denial, audit entries, updated timestamps and global search cache invalidation. The [Project model](../app/Models/Project.php) supplies behavior beyond the controller.

Use two identically seeded databases. Compare final rows and side effects after the same requests. Simulate a lost database connection around commit, duplicate submissions and concurrent edits. Never replay a mutation on PHP after an ambiguous Go timeout. Use transaction boundaries, uniqueness or durable operation IDs where the business action must happen once. Verify prior outcomes before retry.

Then move reads before writes within each group. Prioritize projects, environments, tags and team metadata, then application, database, service and server summaries. Treat reads that call SSH, providers or secret stores as remote operations. Keep creates, deletes, clones, secret changes and deployment triggers on PHP until all their dependent effects have owners. A project create must also produce its production environment.

**Exit** requires the same outcomes through the existing CLI and HTTP fixtures, including rejected requests, cache effects and audit history. Test rolling the route back to PHP with the rows written by Go still present.

### 3. Web identity and Svelte

Start the session feasibility study alongside phase 1. Decide between a tested, narrowly scoped session exchange and an explicit sign-in at cutover. Prefer keeping PHP as the session owner until the decision. A separate sign-in changes user experience and needs product approval. Never let both runtimes independently update the same session payload.

Port login and account flows as a unit with CSRF, session renewal, two-factor recovery, passkeys, OIDC, provider linking, trusted publishers, team switching and logout. Verify direct GET links that switch teams and stale-tab mutations that must still authorize against the resource's team. Keep API token auth separate.

Pilot one Svelte project list using [shared Inertia middleware](../app/Http/Middleware/HandleInertiaRequests.php) and the existing Vite bundle. Then move project details, dashboard, search, canvas, team settings, storage, notifications, server and resource pages. Leave terminal, admin, billing and upgrade pages until their services are ready. Keep the UI selection cookie and Classic fallback. Run real browser journeys for both initial loads and in-app navigation, including validation, back navigation and asset upgrades.

**Exit** requires the [authorization matrix](../tests/Fixtures/authz/matrix.yaml), [Svelte route sweep](../tests/Feature/SvelteRoutesAuthorizationSweepTest.php) translated into external cases where needed, and passing [UI journeys](../e2e/ui). Classic remains PHP-dependent until separately retired.

### 4. Workers, events and integration boundaries

First prove an isolated, repeatable maintenance task against synthetic state. Stop its PHP producer, account for queued, delayed, running and failed jobs, then enable the Go producer. Keep old consumers for their own backlog. Use one scheduler owner per task across nodes. Test missed ticks, time zones, daylight-saving changes, overlapping invocations, lease expiry, shutdown and node drain. Compare [the scheduler](../app/Console/Kernel.php), [Horizon configuration](../config/horizon.php) and [cloud worker split](cloud-horizon-workers.md). Self-hosted and cloud queue placement differ.

Next move outbound notifications to a captured transport, then ordinary provider requests. Publish Go events to the existing Reverb service first. Verify ordering, private team and resource channels, reconnect and terminal behavior. Assess a self-hostable production Pusher-compatible service separately. Keep the terminal process unless its own tests justify replacement.

| Workstream | Scope and acceptance condition |
| --- | --- |
| Git, CI and config | GitHub, GitLab, Bitbucket and Gitea callbacks, GitHub runners, preview approvals, repository config and OIDC. Test raw-body signature checks, event replay, commit status, PR comments, fork policy and exactly one intended deployment. |
| Cloud and DNS | Hetzner, DigitalOcean, Hostinger, Vultr, cloud-init, Cloudflare, domains, certificates, tunnels, proxies and registries. Verify provider errors, limits, partial provisioning, cleanup and reconciliation by provider ID. |
| Teams and billing | Membership changes, invitations, access grants, instance admin, subscriptions, Stripe checkout, webhooks, failed invoices and limits. Use test-mode fixtures, duplicate and out-of-order events. Compare persisted entitlement and notification effects. |
| Secrets and files | Shared variables, integration tokens, Vault, Doppler, Infisical, SSH keys, S3, FTP-family adapters, imports, file browser and archives. Verify inherited values, masking, credential ownership, exact bytes and cleanup after cancellation. |
| MCP and external clients | Tools, resources and prompts, REST bridge, CLI and automation clients. Compare discovery, schemas, tool results, disabled API with MCP enabled, team toggles and provider errors. Retain the PHP bridge until its direct and indirect callers pass. |
| Observability and operations | Sentinel push and pull, fleet metrics, traffic, log drains, image scanning, vulnerability reports, alerts, health and audit. Preserve units, timestamps, retention, deduplication and burst isolation. |

**Exit** requires worker restart and rollback drills, visible queue depth and age, failed-job recovery and no lost or duplicate externally visible actions. Stop new producers before rollback. Drain or reconcile Go jobs with Go workers. Never transfer raw payloads between runtimes.

### 5. Server operations and deployment engine

Start fixture extraction during phase 0. Move execution last. Keep the current helper image protocol and SSH transport behavior until the replacement passes the following steps.

1. Run the existing [parser fixtures](../tests/Fixtures/parser) and every template through both implementations. Compare Compose includes, labels, generated credentials using fixed fixtures, environment interpolation, ports, bind paths, read-only volumes and errors. Export the generated template baseline from the same PHP revision.
2. Reuse [golden fixtures](../tests/Fixtures/golden) for database.start and application.deploy. Implement a Go fixture reader and fake transport. Compare every command, written file, helper operation, HTTP request and failure in order. Include root and non-root, build servers, previews and multi-destination deployments. The existing PHP harness cannot execute Go directly.
3. Add missing transcripts for server validation, provisioning, proxies, service lifecycle, storage, cleanup and scheduled tasks. Then run [disposable SSH journeys](../e2e/ssh-target.sh) for Docker Compose, Dockerfile, image, build packs, Swarm, rollback and health checks. Preserve command cancellation, exit codes, log streaming and redaction.
4. Test database and volume backup, restore, retention, cloning, import, resource migration and [server transfer](server-transfer-full-coverage.md). Run [the transfer suite](../scripts/transfer-test/README.md) in both directions. Match UUID mapping, warnings, credentials, finish checklist and the transferred-away archive rule.
5. Transfer deployment ownership by operation ID. Existing jobs finish on their original runtime. Kill a worker during build, start, proxy switch and cleanup. Recover without duplicate containers, missing volumes or a second external action. Compare state transitions and user-visible progress.

**Exit** requires matching golden transcripts, successful real disposable deployments and restores, and recovery after interruption. Never run both engines against the same live server operation.

### 6. Packaging, upgrades and eventual PHP retirement

Keep [the production image](../docker/production/Dockerfile) and [s6 service ordering](../docker/production/etc/s6-overlay/s6-rc.d) as the baseline. Verify migration, seeding, web, queue, scheduler, Reverb and terminal startup order. Test shutdown under load, process supervision, writable paths, file ownership, health, proxy headers, logs and recovery commands on both architectures. Test cloud worker nodes separately from self-hosted upgrades.

Use [the isolated upgrade guide](upgrade-test.md) on committed builds. Exercise stable to mixed, mixed to newer mixed, rollback to the supported previous application image on the expanded schema, then eventual Go-only upgrades. Test the UI update button and backup separately. The current tool exercises the shell updater. Also test fresh install, reboot, skipped releases and restore from a synthetic backup. Preserve old PHP migration history until a tested bridge exists for all supported sources.

**Exit** requires an explicit Classic retirement decision, a production self-hosted realtime solution, replacement for all PHP-only operational commands, no remaining PHP routes, jobs, delayed work or installer dependencies, and a verified recovery path. Keep destructive schema cleanup and removal of rollback support in a separate approved release.

## Release gates and stop conditions

| Gate | Evidence before expansion | Response to failure |
| --- | --- | --- |
| Development | Go build, unit and race checks, PostgreSQL fixture parity, unchanged PHP CI, no newly ignored differences | Keep the route on PHP. Add a failing behavioral case first. |
| Opt-in test instance | Same external tests, browser journeys where applicable, operator-visible backend identity and latency, no customer data copied | Disable the Go route and preserve sanitized comparison results. |
| Limited rollout | Agreed performance and memory budgets, no unexplained errors, complete authorization and side-effect parity, mixed-version and rollback drill | Stop admission to the affected path. Reconcile in-flight writes before rerouting. |
| Default | Independent self-hosted and cloud results, deployment and backup recovery, documented support window and operator instructions | Restore the previous route or image while keeping the additive schema. Verify post-rollback reads and job counts. |

A permission mismatch, wrong-team response, lost field, unreadable stored value, duplicate side effect or failed restore blocks expansion regardless of benchmark results. Compare sanitized outcomes in CI. Never log tokens, cookies, secret-bearing responses or environment files.

## First implementation backlog

| PR | Deliverable | Dependency and decision |
| --- | --- | --- |
| A | Development-only Go module, isolated CI build, PostgreSQL ID-zero fixture and explicit query proof | Start here. Stop if current schema cannot be preserved. |
| B | Backend-independent HTTP comparison runner, shared synthetic fixtures and migration-aware health tests | Can begin alongside A. Preserve PHP readiness until all startup cases pass. |
| C | Request guard, version route, API switch, membership, rate and audit parity | Depends on A and B. No public traffic. |
| D | Project list and detail with grant filtering, nested environments and concurrency tests | Depends on C. Review measured cost and compatibility before any opt-in routing. |
| E | First reversible project PATCH on independent databases | Depends on D and a decision to proceed. No deployment or billing writes. |

Parallel research can cover session portability, the production WebSocket service and exporting golden cases. Defer implementation of those systems until the pilot establishes a reason to continue. Reassess effort after D using measured work per endpoint and per shared dependency. Route counts alone cannot justify a completion date.

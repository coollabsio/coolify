# PHP and Go runtime parity

PHP is the production reference for existing behavior. Go must preserve the results that users, API clients, and managed servers observe. A route or job registration proves only that a handler exists.

Start with the HTTP method and path, the PHP job class, or the migration filename. Check the [intended differences](../backend/README.md#intended-differences) and [open findings](laravel-go-open-findings.md) before you treat a difference as a defect. Report a missing implementation explicitly. Do not copy a known defect into the other runtime.

## Implementation map

PHP paths start at the repository root. Go paths start in [backend/](../backend/). The Go program in `cmd/coolify/` runs the HTTP server and the worker as separate commands.

| Area | PHP | Go |
| --- | --- | --- |
| REST routes and middleware | `routes/api.php`, `app/Http/Middleware/Api*.php` | `routes/api.go`, `internal/api/router.go`, `bootstrap/api.go` |
| API reads and responses | `app/Http/Controllers/Api/`, `ApiSensitiveData.php` in the middleware directory | `handlers/api/`, `internal/apiview/`, `internal/apipage/`, `internal/redaction/` |
| API validation and writes | API controllers, `app/Rules/`, `app/Actions/` | Resource handlers in `handlers/api/`, [internal/apiwrite/](../backend/internal/apiwrite/README.md), `bootstrap/writes.go` |
| Authorization | `app/Policies/`, `app/Providers/AuthServiceProvider.php`, `app/Http/Middleware/SwitchToResourceTeam.php` | `internal/access/`, `internal/scopes/`, checks in the resource handler and write path |
| Svelte pages and forms | `routes/web.php`, `app/Http/Controllers/Web/`, `app/Http/Middleware/HandleInertiaRequests.php` | `routes/web/web.go`, `bootstrap/web/`, `handlers/web/`, [internal/websession/](../backend/internal/websession/README.md), `internal/inertia/`, `internal/webform/` |
| Webhooks | `routes/webhooks.php`, `app/Http/Controllers/Webhook/` | `routes/webhooks.go`, `handlers/webhooks/` |
| MCP | `routes/ai.php`, `app/Mcp/` | `routes/mcp.go`, `internal/mcp/` |
| Models and storage | `app/Models/`, model casts, mutators, and events | [models/](../backend/models/README.md), `internal/database/`, resource SQL and `internal/apiwrite/` |
| Database schema | `database/migrations/`, `database/seeders/` | `database/migrations/`, [internal/schema/](../backend/internal/schema/README.md) |
| Jobs and queue transfer | `app/Jobs/`, queued actions in `app/Actions/`, `app/Queue/GoHandoff.php` | `cmd/coolify/jobs.go`, `internal/jobs/`, [internal/live/](../backend/internal/live/README.md), `internal/handoff/`, `internal/horizon/` |
| Commands and schedule | `app/Console/Commands/`, `app/Console/Kernel.php`, `routes/console.php` | `cmd/coolify/`, `internal/operator/`, `internal/scheduler/`, `internal/schedule/` |
| Application deployment | `queue_application_deployment()` in `bootstrap/helpers/applications.php`, `app/Jobs/ApplicationDeploymentJob.php` | `internal/deployqueue/`, `internal/jobs/deploy/deploy.go`, `internal/deploy/` |
| Database and service start | `app/Actions/Database/Start*.php`, `app/Actions/Service/` | `internal/jobs/deploydb/`, `internal/dbstart/`, `internal/jobs/deploysvc/`, `internal/servicefiles/` |
| Compose parsing | `serviceParser()` and `applicationParser()` in `bootstrap/helpers/parsers.php` | `internal/compose/`, `internal/composestore/` |
| Remote commands and files | `bootstrap/helpers/remoteProcess.php`, `app/Actions/Docker/` | [internal/remote/](../backend/internal/remote/README.md) and the calling job or action |
| Notifications and events | `app/Notifications/`, `app/Events/`, `routes/channels.php` | `internal/notify/`, `internal/broadcast/`, `internal/realtime/` |

Classic uses PHP only (`app/Livewire/` and `resources/views/`). Go alone provides the Workers page, the `/api/v1/workers` routes, and the worker management tools. See the [roadmap](laravel-go-roadmap.md#pilot-status) for other exceptions, including cleanup jobs that Go runs directly on schedule.

### Example of a project update

For `PATCH /api/v1/projects/{uuid}`, trace the route before you change a common validator.

1. In [routes/api.php](../routes/api.php), find the `write` ability and [ProjectController::update_project](../app/Http/Controllers/Api/ProjectController.php). Check the project lookup and the [project policy](../app/Policies/ProjectPolicy.php).
2. In [routes/api.go](../backend/routes/api.go), find `PATCH /projects/{uuid}`. Follow [ProjectUpdate](../backend/internal/api/router.go) to [projects.Update](../backend/handlers/api/projects/update.go). This handler uses its own [validation](../backend/handlers/api/projects/validation.go).
3. Check [LaravelGoProjectPatchTest.php](../tests/Feature/LaravelGoProjectPatchTest.php) for the expected permissions, saved metadata, cache changes, and audit history. The main comparison script includes this case.

## Shared contracts

| Boundary | What to keep equal |
| --- | --- |
| HTTP | Compare the method, path, token abilities, status, headers, JSON types, omitted fields, nulls, error bodies, and secret masking. Read the record again after a write. Check that a rejected write has no unintended effects. |
| API specification | The OpenAPI attributes in PHP describe shared operations. `php artisan generate:openapi` includes [Go-only paths](../backend/openapi.yaml) in the root [openapi.yaml](../openapi.yaml) and `openapi.json`. The [API tests](../e2e/api/) use the root specification by default. |
| Access | Use [matrix.yaml](../tests/Fixtures/authz/matrix.yaml) for expected results by actor. Test no login, missing abilities, limited grants, and another team's IDs. After a team switch in another tab, check permissions and related IDs against the loaded resource's team. |
| Svelte | The same [pages](../resources/js/inertia/pages/) consume both responses. Compare component names, shared and page props, redirects, validation errors, session changes, and partial reloads. Check `backend/bootstrap/web/generated.json` for shared route checks and `routes.json` beside it for Go additions. |
| Persistence | Compare defaults, casts, encrypted values, related rows, and side effects of model events. Check PostgreSQL types and constraints even when PHP tests pass on SQLite. Go also supports a separate SQLite installation. |
| Jobs | Match the PHP class, named arguments, model IDs, queue, delay, retry limits, timeout, locks, and failure handling. Check dispatch after commit and the final rows, events, and notifications. Go must also read pending Horizon jobs on upgrade. |
| Managed servers | Compare the order and full text of commands, written files, provider requests, and errors. Include a non-root case. Check the stored Compose parser version before you compare output. |

### Schema changes

Add a new PHP migration. Keep released migrations unchanged. Follow the [migration guide](../backend/internal/schema/README.md#add-a-migration) to run `scripts/convert-laravel-go-migrations` and review the matching Go file and its entry in `migrations.go`. Resolve each `// CHECK:` marker by hand. Both runtimes share the names and batches in the PostgreSQL `migrations` table.

Add representative old rows to `scripts/laravel-go-schema-support/fill.php` for data changes. Check whether the [SQLite schema](../backend/README.md#with-sqlite) also needs an update.

## Test procedures

Run commands from the repository root on the host. **Never run Pest in a development container.** Its database settings can direct a database refresh to development data.

### Scoped regression tests

Choose the smallest test that observes the change. For a defect, reproduce the failure first. Run the same case after the fix. Check the expected result independently of agreement between runtimes.

| Change | Test |
| --- | --- |
| Project validation in Go | `(cd backend && go test -run '^TestPatch' ./handlers/api/projects)` |
| PHP authorization | Add the actor rows to the matrix. Run `php artisan test --compact tests/Feature/AuthorizationMatrixTest.php`. |
| Deployment in PHP | Add a case under `tests/Fixtures/golden/applications/`. Run `php artisan test --compact tests/Golden/ApplicationsGoldenTest.php`. Review the complete transcript before you accept a change. |
| Compose output | Add a case to `service-reference.yaml` or `application-reference.yaml` in [the parser fixtures](../tests/Fixtures/parser/). Run `php artisan test --compact tests/Feature/ServiceParserReferenceTest.php`. Go reads the same fixtures with `(cd backend && go test -run 'Reference$' -skip Template ./internal/compose)`. |
| API or UI behavior | Use the same spec from `e2e/api/` or `e2e/ui/` against each approved disposable instance. Compare the response and saved state, or the result visible in the browser. |

### Compatibility checks that require approval

**Ask before you run any Laravel Go compatibility check**, including inventory checks and development fixture seeding. See [AGENTS.md](../AGENTS.md#laravel-go-compatibility-checks) and the [comparison prerequisites](../backend/README.md#compare-go-with-php). Keep write tests on disposable databases. Use synthetic data.

| Evidence | Command after approval |
| --- | --- |
| Route and job registration only | Run the [inventory command](laravel-go-roadmap.md#pilot-status). |
| Resource list | `scripts/test-laravel-go-extended resources` |
| API writes, webhooks, or MCP | `scripts/test-laravel-go-writes tags` for tags. Select another case by filename without `.php` from `tests/Support/LaravelGoWrites/`. |
| Access rules in Go | `scripts/test-laravel-go-access` checks the matrix and attempts access outside the allowed team or grants. |
| Web sessions and shared props | `scripts/test-laravel-go-web --core`. For a page group, use `scripts/test-laravel-go-web --group=page-settings` for Settings. |
| Deployment jobs | `scripts/test-laravel-go-live-jobs deploy_golden` compares Go with PHP for the application golden fixtures. Select other cases from `tests/Support/LaravelGoLiveJobs/`. |
| Queue import or schedule | Run `scripts/test-laravel-go-live-jobs import` or `scripts/test-laravel-go-live-jobs scheduler`. |
| SSH, SCP, and HTTP | `scripts/test-laravel-go-remote` |
| All Compose versions | `scripts/compare-laravel-go-compose` uses PHP from `HEAD` and Go from the working tree. It excludes uncommitted PHP edits. |
| Migration results | `scripts/test-laravel-go-schema` compares schema and rows after fresh installs and upgrades. |
| Core API, project updates, and queues | `scripts/test-laravel-go` also runs all Go tests with the race detector. Use the separate scripts above for other areas. |
| Persistent development fixtures | `scripts/seed-laravel-go-dev --all` adds [development data](../scripts/laravel-go-dev-support/README.md) and checks Go reads. The fixtures remain after the temporary tokens are removed. |

Report which cases ran for each runtime, which checks need approval, and any remaining differences. A comparison with recorded server replies cannot prove that a real server accepts the commands.

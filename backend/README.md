# Coolify API pilot

This development module uses the [Laravel for Go router](https://github.com/laravel/go-framework/blob/v0.5.0/docs/routing.md) and HTTP kernel. PHP still serves every production request, writes the schema and issues tokens. The Go code reads PostgreSQL through pgx and explicit queries so that zero remains a valid ID.

## Run the comparison

From the repository root, install the PHP dependencies with Composer. Use Go 1.27.3, a C compiler for the race detector, PHP CLI with PostgreSQL and Redis support, and Docker.

```bash
scripts/test-laravel-go
```

The script starts disposable PostgreSQL 15 and Redis 7 containers on automatically assigned loopback ports. It runs Go tests with the race detector, builds the binary, then runs [the PHP comparison](../tests/Feature/LaravelGoApiParityTest.php). The test migrates a private schema, creates synthetic teams and tokens, and compares HTTP status, content type, cache policy, rate limit and response body. It launches the binary with `--request` and sends a request on stdin for each comparison. The default comparison needs no HTTP listener or development database. The script removes the containers and binary on exit.

The [project update comparison](../tests/Feature/LaravelGoProjectPatchTest.php) uses two independently migrated schemas in the disposable database, with matching fixtures and separate Redis prefixes. It checks validation, grants, stored rows, timestamps, cache eviction and encrypted audit history. It also checks duplicate and concurrent edits, PHP takeover and a forced database disconnect at commit.

Set `COOLIFY_TEST_CLI` to the absolute path of a built Coolify CLI when running the script to include the [CLI check](cli_test.go). It uses a temporary CLI home and a loopback test server for project update and read-back, environments, tags and team metadata. PHP also reads back the result.

The Go tests separately exercise requests in the same process, including concurrent teams, expiry of rate limits and PostgreSQL rejecting a write. Running `go test ./...` alone skips integration cases without TEST_DATABASE_URL and TEST_REDIS_URL. Use the script for a complete check.

## Extended API and job checks

Use `scripts/test-laravel-go-extended` for the extra reads or give it fixture groups, for example `scripts/test-laravel-go-extended resources apps databases services environment`. The [PHP comparisons](../tests/Support/LaravelGoExtended/) cover access rules, field values, redaction and errors. The full script also checks [project and environment mutations](../tests/Feature/LaravelGoProjectCrudTest.php) and the [isolated job worker](cmd/jobs/README.md). See the [inventory](../docs/laravel-go-roadmap.md#pilot-status) for coverage.

With the Jean development environment running, use `scripts/seed-laravel-go-dev --all` from the repository root. This [seed and read check](../scripts/laravel-go-dev-support/README.md) leaves synthetic projects in the branch database. It removes its temporary tokens. It sends requests through the Go kernel in the app container without changing public routes.

Keep `COOLIFY_EXTENDED_API` off outside isolated tests. Setting it to true adds reads for applications, services, databases, servers, deployments, configuration, backups, tasks, team data and other resources. Use the same encryption keys as the PHP test installation for encrypted columns. When you also enable both [project write flags](#opt-in-to-project-updates), the extended router can create and delete projects and create, edit and delete environments. These operations need more database privileges than the original PATCH. Use the disposable test database for them. Do not give the development reader write privileges.

Known limits of the comparisons include the following.

- Live Sentinel data can return 503. Recorded series cover data conversion.
- A read creates missing notification settings, as in PHP, only with `COOLIFY_API_EFFECTS=true`. Without it, the request returns 503.
- Go hides the backup messages of a database that needs a value from a secret manager. PHP gets the value from the provider and shows the redacted message.
- Go looks up DNS records for each request. PHP keeps the result for 60 seconds. Go shows `Error loading private key` as the public key for PuTTY and XML keys and for curves outside the Go standard library.
- The configuration export reads the service templates from `templates/service-templates-latest.json`. PHP uses the downloaded templates when it has them.
- For an administrator with sensitive access, PHP can return 500 for `GET /databases` when a listed database has the same numeric ID as an unlisted database of another engine with a backup message. Go returns the list.
- PHP still handles `GET /servers/{uuid}/registries` and `GET /servers/import/check`, because they connect to a server.
- The worker records intended effects. It cannot consume Horizon jobs or deliver changes to live providers or servers. The deployment and database start tests use recorded replies.

## Additional migration checks

- The Svelte project list can use `COOLIFY_GO_WEB_PROJECTS`, the absolute path to the executable built from `./cmd/web-projects`. PHP authenticates the user, resolves access grants and passes the permitted scope through stdin. The reader uses a read-only PostgreSQL connection. The response header `X-Coolify-Project-Summary` identifies the reader when enabled. Unsupported scopes, timeouts and invalid output fall back to PHP.
- `cmd/maintenance` runs scheduled delivery cleanup only in the isolated test schema. Tests cover ownership, overlapping ticks, cancellation and PHP recovery. The notification and event tests capture token failure webhooks and private deployment broadcasts. PHP owns the production scheduler, queue and delivery.
- The golden tests compare generated commands and files in memory. They use simulated server responses, certificate placeholders and fixture storage names. They do not execute SSH commands. Run `scripts/compare-laravel-go-compose` from the repository root to compare the Compose parsers in `internal/compose` with PHP. It covers the reference cases, all templates, `scripts/laravel-go-compose-support/scenarios.yaml` and the parser calls of the other Pest tests, and prints one line per difference. It uses committed PHP code and the current Go working tree. Pass a template name, `reference` or `scenarios` to run only that part.
- Run `scripts/test-laravel-go-image` on Linux with Docker to test the optional mixed image from committed HEAD. The Go API listens on loopback with writes and request effects disabled. Set `COOLIFY_GO_ENABLED=false` to stop the private API. Clear `COOLIFY_GO_WEB_PROJECTS` separately to disable the web reader. See the [disposable upgrade and rollback test](../docs/upgrade-test.md#test-the-laravel-go-pilot-and-recover-the-php-image).

For the [external project journey](../e2e/ui/project-summaries.spec.ts), use a separate disposable installation configured for the [Playwright suite](../e2e/playwright.config.ts). Its setup creates tokens and a team and removes resources with the test prefix. Run it after upgrade and rollback checks because the extra membership changes the VM fingerprint.

```bash
cd e2e
EXPECT_GO_PROJECT_SUMMARY=1 npx playwright test --project=ui ui/project-summaries.spec.ts
```

Omit `EXPECT_GO_PROJECT_SUMMARY` on a PHP installation. The same test checks cross-team visibility, server names, counts, the environment link and Back navigation.

## Run against synthetic data

For manual development only, provide DATABASE_URL through the environment for a disposable database initialized by PHP. Supply a role with SELECT permission only. The binary also requests read-only transactions. It does not load the PHP .env file. From backend/ run `go run . --port 8081` to bind only to loopback. Stop the process to remove the pilot. Do not expose it through a production proxy.

| GET path | Behavior |
| --- | --- |
| /api/health and /api/v1/health | PHP migration readiness. A missing migrations table or outstanding file returns 503. Other database errors yield 200 as in PHP. This is not a database availability check. |
| /api/v1/version | Existing bearer token with read permission. Returns the configured Coolify version. |
| /api/v1/projects | Projects visible to both the member and the token. |
| /api/v1/projects/{uuid} | A visible project and its visible environments. Inaccessible projects return 404. |
| /api/v1/projects/{uuid}/environments | Environment summaries filtered by membership and token grants. |
| /api/v1/tags | Tags for the token team. Requires whole-team access. |
| /api/v1/teams, /api/v1/team and /api/v1/teams/current | The token team as a list or a single object. Requires whole-team access. |
| /api/v1/servers/{uuid}/resources | Application, database and service summaries on an authorized server. A server grant alone gives no access to individual resources. |

COOLIFY_ROOT defaults to the parent directory. COOLIFY_VERSION defaults to the stable entry in release.json. MIGRATION_ENABLED defaults to true. Restart after changing migration files. COOLIFY_CLOUD defaults to false. Enable it only in a controlled cloud test because it changes the API switch and IP rules. API_RATE_LIMIT and API_FAILED_REQUEST_RATE_LIMIT default to 200 and 30 per minute.

## Compare request side effects

By default Go uses local counters and a read-only database connection. Both test scripts enable shared state on disposable services. To reproduce that mode manually, set these values in the Go process environment.

| Setting | Required value |
| --- | --- |
| COOLIFY_API_EFFECTS | `true` |
| COOLIFY_CACHE_URL | Redis URL for Laravel's cache database, usually database 1. Keep the queue on its configured database. |
| REDIS_PREFIX and CACHE_PREFIX | The exact PHP Redis connection prefix and cache prefix. Both must be nonempty. Use standalone Redis with Laravel's default serializer settings. |
| DATABASE_URL | The same synthetic PostgreSQL database as PHP. The request pool stays read-only. The second pool needs permission to update only last_used_at and updated_at on personal_access_tokens, insert audit_events, read the returned ID and use the audit ID sequence. |
| COOLIFY_ROOT | A matching PHP checkout with writable log storage. |
| COOLIFY_QUEUE_URL, HORIZON_PREFIX and APP_KEY | Redis URL of Laravel's queue database, the Horizon prefix and the key of PHP. Go hands the alert for a blocked token to the PHP queue with them. |
| APP_ENV, LOG_AUDIT_LEVEL, LOG_AUDIT_DAYS and LOG_REDACTION_ENABLED | Optional. The settings of the audit log channel in PHP. |

Go records token usage before throttling and shares the [failed request blocks](../app/Http/Middleware/ThrottleFailedApiRequests.php) and normal request limits with PHP. A failed Redis lookup returns 503. A failed write after a denial is logged. Go writes authentication failures to audit_events and uses the PHP cache keys for duplicate suppression. Go appends the same line as PHP to the optional daily log `storage/logs/audit-<date>.log` (`internal/auditlog`) and queues the daily team alert for a newly blocked token. No queue worker is needed for the comparison.

Both APIs order projects and environments by ascending ID. Server summaries retain the resource type order and sort by ID within each type. Trusted proxy DNS answers expire after ten seconds. Each Go process keeps its own DNS cache.

## Opt in to project updates

`PATCH /api/v1/projects/{uuid}` is disabled by default. On an isolated instance, enable both `COOLIFY_API_EFFECTS=true` and `COOLIFY_PROJECT_WRITES=true`. The latter requires the former. Give the writer role UPDATE permission on only the name, description and updated_at columns of projects in addition to the permissions above. Supply the current PHP installation’s `APP_KEY` to the Go process through its environment. With writes enabled, startup fails if the key is missing or invalid for AES-256-CBC. A valid key from a different installation will produce unreadable history. Restart the writer with the new key when rotating keys and keep the previous keys available to PHP readers.

The webhook routes below `/webhooks` are also disabled by default. `COOLIFY_GO_WEBHOOKS=true` registers them and requires `COOLIFY_API_EFFECTS=true`. They have no API token, so each handler in `internal/webhooks` checks the signature of the delivery.

The MCP server at `POST /mcp` is also disabled by default. `COOLIFY_GO_MCP=true` registers it and requires `COOLIFY_API_WRITES=true` and `COOLIFY_PROJECT_WRITES=true`. A tool that belongs to an API route calls this route in the same process with the token of the client. The tools, prompts and texts are in `internal/mcp/server.json`, which `LARAVEL_GO_UPDATE_METADATA=1 php artisan test --compact tests/Feature/LaravelGoMcpMetadataTest.php` writes from the PHP classes. To send the requests of an API write case through its MCP tools, set `LARAVEL_GO_MCP` to a file for the list of used actions and select the case with `LARAVEL_GO_CASES`.

Use a token with write access to the project. The JSON body accepts name and description. Omitted values stay unchanged. A null name becomes an empty string and a null description clears the description. A successful response returns 201, including for a repeated update. Invalid fields return 422. The pilot rejects malformed query encoding and limits JSON input to 1 MiB.

Go locks the team-owned row before merging changes. Go strips URL credentials from the audit copies of names and descriptions and encrypts the changes with [Laravel Go crypt](https://github.com/laravel/go-framework/blob/v0.5.0/docs/encryption.md). The JSON payload matches the [Eloquent encrypted array cast](https://laravel.com/docs/12.x/eloquent-mutators#encrypted-casting). Go writes the changed row and audit entry in [one transaction](https://go.dev/doc/database/execute-transactions). The pilot rolls back if audit preparation or persistence fails. PHP normally treats audit failures as best effort. Go evicts the team's search cache after commit and also on an uncertain commit result. A cache failure is logged.

If commit fails, Go returns 503 and does not retry. After a timeout or unknown outcome, read the project and check its audit history before deciding whether to submit another change. To roll back, stop sending updates to Go, let outstanding requests finish and restart with project writes disabled. PHP can read and edit the same rows without a database migration. Never automatically replay the original request on PHP.

## Limits before rollout

Keep public traffic on PHP. The pilot covers only the routes above. Verify deployment-specific proxies and cloud settings separately. The [benchmark](../docs/laravel-go-benchmark.md) measures successful reads and opt-in project writes. It excludes denials, queue delivery and recovery from service failures. See the [roadmap](../docs/laravel-go-roadmap.md) for release gates.

## Benchmark PHP and Go

Run [the isolated benchmark](../docs/laravel-go-benchmark.md) from the repository root with `scripts/benchmark-laravel-go`. The two servers use committed HEAD. The tool emits CSV on stdout and progress on stderr. Run the compatibility suite before interpreting performance numbers.

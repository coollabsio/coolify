# Coolify read-only API pilot

This development module uses the [Laravel for Go router](https://github.com/laravel/go-framework/blob/v0.5.0/docs/routing.md) and HTTP kernel. PHP still serves every production request, writes the schema and issues tokens. The Go code reads PostgreSQL through pgx and explicit queries so that zero remains a valid ID.

## Run the comparison

From the repository root, install the PHP dependencies with Composer. Use Go 1.27.3, a C compiler for the race detector, PHP with PostgreSQL support, and Docker.

```bash
scripts/test-laravel-go
```

The script starts a disposable PostgreSQL 15 container on an automatically assigned loopback port. It runs Go tests with the race detector, builds the binary, then runs [the PHP comparison](../tests/Feature/LaravelGoApiParityTest.php). The test migrates a private schema, creates synthetic teams and tokens, and compares HTTP status, content type, cache policy, rate limit and response body. It launches the binary with `--request` and sends a request on stdin for each comparison. No HTTP listener or development database is required. The script removes the container and binary on exit.

The Go tests separately exercise requests in the same process, including concurrent teams, expiry of rate limits and PostgreSQL rejecting a write. Running `go test ./...` alone skips PostgreSQL cases unless TEST_DATABASE_URL is set. Use the script for a complete check.

## Run against synthetic data

For manual development only, provide DATABASE_URL through the environment for a disposable database initialized by PHP. Supply a role with SELECT permission only. The binary also requests read-only transactions. It does not load the PHP .env file. From backend/ run `go run . --port 8081` to bind only to loopback. Stop the process to remove the pilot. Do not expose it through a production proxy.

| GET path | Behavior |
| --- | --- |
| /api/health and /api/v1/health | PHP migration readiness. A missing migrations table or outstanding file returns 503. Other database errors yield 200 as in PHP. This is not a database availability check. |
| /api/v1/version | Existing bearer token with read permission. Returns the configured Coolify version. |
| /api/v1/projects | Projects visible to both the member and the token. |
| /api/v1/projects/{uuid} | A visible project and its visible environments. Inaccessible projects return 404. |

COOLIFY_ROOT defaults to the parent directory. COOLIFY_VERSION defaults to the stable entry in release.json. MIGRATION_ENABLED defaults to true. Restart after changing migration files. COOLIFY_CLOUD defaults to false. Enable it only in a controlled cloud test because it changes the API switch and IP rules. API_RATE_LIMIT and API_FAILED_REQUEST_RATE_LIMIT default to 200 and 30 per minute.

## Limits before rollout

- The [PHP middleware](../app/Http/Middleware/ThrottleFailedApiRequests.php) and Sanctum remain responsible for shared limits, failure notifications, token usage timestamps and audit records. Go uses process-local counters and does not send notifications or write any of these records. The failed-request limit covers the three protected pilot endpoints. Unregistered routes remain outside the pilot.
- Go resolves trusted proxy hostnames through the system resolver without the PHP hostname cache. Verify real proxy and cloud deployments separately. No production proxy settings were changed.
- Go orders projects and nested environments by ID. The PHP queries have no explicit order. The comparison checks the fixture order. Resolve the ordering contract before switching traffic.
- The [roadmap](../docs/laravel-go-roadmap.md) requires performance measurements and ownership of all observable effects before rollout. Keep public traffic on PHP until those gates pass.

## Benchmark PHP and Go

Run [the isolated benchmark](../docs/laravel-go-benchmark.md) from the repository root with `scripts/benchmark-laravel-go`. The two servers use committed HEAD. The tool emits CSV on stdout and progress on stderr. Run the compatibility suite before interpreting performance numbers.

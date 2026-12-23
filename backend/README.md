# Coolify read API pilot

This development module uses the [Laravel for Go router](https://github.com/laravel/go-framework/blob/v0.5.0/docs/routing.md) and HTTP kernel. PHP still serves every production request, writes the schema and issues tokens. The Go code reads PostgreSQL through pgx and explicit queries so that zero remains a valid ID.

## Run the comparison

From the repository root, install the PHP dependencies with Composer. Use Go 1.27.3, a C compiler for the race detector, PHP CLI with PostgreSQL and Redis support, and Docker.

```bash
scripts/test-laravel-go
```

The script starts disposable PostgreSQL 15 and Redis 7 containers on automatically assigned loopback ports. It runs Go tests with the race detector, builds the binary, then runs [the PHP comparison](../tests/Feature/LaravelGoApiParityTest.php). The test migrates a private schema, creates synthetic teams and tokens, and compares HTTP status, content type, cache policy, rate limit and response body. It launches the binary with `--request` and sends a request on stdin for each comparison. No HTTP listener or development database is required. The script removes the containers and binary on exit.

The Go tests separately exercise requests in the same process, including concurrent teams, expiry of rate limits and PostgreSQL rejecting a write. Running `go test ./...` alone skips integration cases without TEST_DATABASE_URL and TEST_REDIS_URL. Use the script for a complete check.

## Run against synthetic data

For manual development only, provide DATABASE_URL through the environment for a disposable database initialized by PHP. Supply a role with SELECT permission only. The binary also requests read-only transactions. It does not load the PHP .env file. From backend/ run `go run . --port 8081` to bind only to loopback. Stop the process to remove the pilot. Do not expose it through a production proxy.

| GET path | Behavior |
| --- | --- |
| /api/health and /api/v1/health | PHP migration readiness. A missing migrations table or outstanding file returns 503. Other database errors yield 200 as in PHP. This is not a database availability check. |
| /api/v1/version | Existing bearer token with read permission. Returns the configured Coolify version. |
| /api/v1/projects | Projects visible to both the member and the token. |
| /api/v1/projects/{uuid} | A visible project and its visible environments. Inaccessible projects return 404. |

COOLIFY_ROOT defaults to the parent directory. COOLIFY_VERSION defaults to the stable entry in release.json. MIGRATION_ENABLED defaults to true. Restart after changing migration files. COOLIFY_CLOUD defaults to false. Enable it only in a controlled cloud test because it changes the API switch and IP rules. API_RATE_LIMIT and API_FAILED_REQUEST_RATE_LIMIT default to 200 and 30 per minute.

## Compare request side effects

By default Go uses local counters and a read-only database connection. Both test scripts enable shared state on disposable services. To reproduce that mode manually, set these values in the Go process environment.

| Setting | Required value |
| --- | --- |
| COOLIFY_API_EFFECTS | `true` |
| COOLIFY_CACHE_URL | Redis URL for Laravel's cache database, usually database 1. Keep the queue on its configured database. |
| REDIS_PREFIX and CACHE_PREFIX | The exact PHP Redis connection prefix and cache prefix. Both must be nonempty. Use standalone Redis with Laravel's default serializer settings. |
| DATABASE_URL | The same synthetic PostgreSQL database as PHP. The request pool stays read-only. The second pool needs permission to update only last_used_at and updated_at on personal_access_tokens, insert audit_events, read the returned ID and use the audit ID sequence. |
| COOLIFY_ROOT | A matching PHP checkout with Artisan, Composer dependencies, writable log storage and isolated PHP database, Redis and queue settings. PHP CLI must be on PATH. |

Go records token usage before throttling and shares the [failed request blocks](../app/Http/Middleware/ThrottleFailedApiRequests.php) and normal request limits with PHP. A failed Redis lookup returns 503. A failed write after a denial is logged. Go writes authentication failures to audit_events and uses the PHP cache keys for duplicate suppression. PHP CLI handles the optional daily log and queues team alerts for newly blocked tokens. The commands receive an audit ID or token digest on standard input. No queue worker is needed for the comparison.

Both APIs order projects and nested environments by ascending ID. Trusted proxy DNS answers expire after ten seconds. Each Go process keeps its own DNS cache.

## Limits before rollout

Keep public traffic on PHP. The pilot covers only the routes above. Verify deployment-specific proxies and cloud settings separately. The [benchmark](../docs/laravel-go-benchmark.md) measures successful reads. It excludes the cost of PHP CLI on denials, queue delivery and recovery from service failures. The Go process limits PHP CLI work to two concurrent commands with a five-second timeout each. Failures are logged without retry. See the [roadmap](../docs/laravel-go-roadmap.md) for release gates.

## Benchmark PHP and Go

Run [the isolated benchmark](../docs/laravel-go-benchmark.md) from the repository root with `scripts/benchmark-laravel-go`. The two servers use committed HEAD. The tool emits CSV on stdout and progress on stderr. Run the compatibility suite before interpreting performance numbers.

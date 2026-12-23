# PHP-FPM and Laravel Go read benchmark

Use [scripts/benchmark-laravel-go](../scripts/benchmark-laravel-go) to compare the current PHP API with the [Go pilot](../backend/README.md). Nothing is sent to a running Coolify installation. Both backends come from the same **committed HEAD**. The measurement tools come from the working tree. Commit backend changes before measuring them.

## Run

Use a local Linux Docker daemon with cgroup v2, Python 3, Git, tar, Go 1.27.3 and Composer with PHP compatible with composer.lock. The first run downloads images and dependencies. Docker Desktop and remote daemons do not expose the required local container counters. The test can saturate the host. Use an idle machine for comparisons.

From the repository root, run the default matrix and save stdout.

```bash
scripts/benchmark-laravel-go > results.csv
```

A short check exercises both dataset sizes at one concurrency level.

```bash
scripts/benchmark-laravel-go -concurrency 1 -warmup 1s -duration 2s
```

For a release decision, use longer measurements and independent repetitions.

```bash
scripts/benchmark-laravel-go -concurrency 1,10,50,100 -warmup 3s -duration 15s -runs 3 > repeated.csv
```

Progress and the measured revision go to stderr. Keep results only on exit code zero. Expect 48 data rows per full run. Each pair alternates which runtime starts first across concurrency levels. Repetitions reverse the initial order. Compare matching rows across repetitions and report the spread. Do not average percentiles or combine unrelated routes into a single speedup.

## Workload and isolation

- The runner exports the application to a private temporary directory and installs production dependencies without development packages. It builds the pilot and a separate [Go load generator](../backend/benchmark/main.go).
- PostgreSQL 15 starts in a new network namespace with only loopback. Redis, PHP-FPM, Go, Nginx, setup and load clients join that namespace. No host ports, Docker socket mounts, production environment files, agents or SSH targets are needed. Normal exit removes the containers, database and temporary files.
- PHP migrates an empty database. [The seed script](../backend/benchmark/seed.php) creates two teams with 10 and 1,000 projects, distinct users and read tokens. One project in each team uses the normal model hooks and production environment. The other rows supply list data only. This tests team size in one installation. It does not simulate thousands of running workloads.
- Both runtimes use the same [Nginx instance](../backend/benchmark/nginx.conf) and HTTP keep-alive without TLS or compression. Nginx uses FastCGI for PHP and HTTP for Go. Neither runtime receives traffic while measuring the other. Container health probes are disabled.
- PHP uses the production Dockerfile's pinned PHP base, production mode, cached routes and config, Redis and the production OPcache settings. The runner verifies the FPM SAPI and that PHP cached public/index.php. This is an API-only deployment without the production worker fleet. The Go pilot uses a read-only PostgreSQL connection pool. Both limits are raised for the load test.
- The two servers must agree on each response before timing starts. JSON object key order is ignored. The client also checks the expected project count or UUID. Every timed request must return HTTP 200 and the same body as its own preflight. A timeout, mismatch or non-200 stops the run. The separate [compatibility test](../tests/Feature/LaravelGoApiParityTest.php) covers denied requests and response headers.

| CSV endpoint | Request | Fixture |
| --- | --- | --- |
| health | GET /api/v1/health | Migration readiness, no token |
| version | GET /api/v1/version | Small team's read token |
| projects | GET /api/v1/projects | Both team sizes |
| detail | GET /api/v1/projects/{uuid} | One project with one environment in each team |

## Read the measurements

Each client issues the next request when the last response is complete. Concurrency is the number of such clients, independent of server worker counts. This closed-loop test measures throughput under a fixed number of outstanding requests. It does not simulate a fixed arrival rate. The default warmup is one second per row. Measurement lasts five seconds plus the time to finish outstanding requests.

| CSV fields | Meaning |
| --- | --- |
| run, projects, endpoint, concurrency, runtime | Repeat number, team size, request, clients and implementation |
| requests, seconds, rps | Completed requests, elapsed time including drain, and requests per second |
| mean_ms, p95_ms, p99_ms | Client time through body consumption and validation. Percentiles use nearest rank. Short runs with few observations have noisy tails. |
| cpu_pct | Change in application container CPU time divided by wall time. One fully used core is 100%. CPU milliseconds per request equal 10 × cpu_pct / rps. |
| idle_mib, warm_mib, peak_mib | Container anonymous memory plus shared memory before the first request, after warmup and at the highest sample during the row. Sampling every 20 ms can miss brief peaks. Workers and pools can persist across rows. |
| sql_per_request | Delta in [pg_stat_statements](https://www.postgresql.org/docs/15/pgstatstatements.html) calls in the application database, divided by completed requests. Utility statements are excluded. The observer uses another database. |

CPU and memory use [cgroup v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) per application container. These exclude Nginx, Redis, PostgreSQL, the load generator and background jobs. The results describe these two implementations on this host. PHP still performs work such as updating token usage and sharing rate limits in Redis. Go has process-local counters and omits those writes. Keep PHP in charge of production until [the migration gates](laravel-go-roadmap.md) pass and measure again after the missing effects are implemented.

## Phase 1 baseline

[All 48 measurements](benchmarks/laravel-go-phase-1.csv) · [Measured revision](https://github.com/coollabsio/coolify/commit/707f1e3c987909c2fe6615b4fa1f031e68f22a54) · 2026-12-23

One default run on a shared Linux x86-64 development host with an Intel Core i5-12400F and 12 logical CPUs. Docker 29.9.3, PHP-FPM 8.4.29 with OPcache, Go 1.27.3, Laravel Go v0.5.0, Nginx 1.30.9, PostgreSQL 15.20 and Redis 7.4.12. The FPM pool used the base image's on-demand policy with up to 20 children. Go allowed eight database connections. The two teams shared the same database. All measured responses passed the status and body checks.

At 50 concurrent clients the project list showed the effect of response size.

| Projects | Runtime | Requests/s | p95 ms | p99 ms | Peak MiB | SQL calls/request |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 10 | PHP | 400 | 159.3 | 180.8 | 101.3 | 7.02 |
| 10 | Go | 13,352 | 7.6 | 12.6 | 15.5 | 3.00 |
| 1,000 | PHP | 141 | 478.7 | 598.3 | 155.2 | 7.04 |
| 1,000 | Go | 1,565 | 62.6 | 85.0 | 36.1 | 3.00 |

Throughput for Go was 33.4 times the PHP throughput on the smaller list and 11.1 times on the larger one. Both results include differences in database work, connection management and request bookkeeping. Treat them as a baseline for this pilot. Repeat with equivalent token tracking and rate-limit storage before estimating production capacity.

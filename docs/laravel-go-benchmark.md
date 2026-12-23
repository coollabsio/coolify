# PHP-FPM and Laravel Go API benchmark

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
- PHP uses the production Dockerfile's pinned PHP base, production mode, cached routes and config, Redis and the production OPcache settings. The runner verifies the FPM SAPI and that PHP cached public/index.php. This is an API-only deployment without the production worker fleet. Go uses a read-only PostgreSQL pool and a second pool for token and audit writes, each limited to eight connections. In the default matrix, the benchmark role can update only the two token timestamps and insert audit events. Both runtimes use the same Redis cache and raised request limit.
- Before PHP uses the first token, the runner verifies that Go changes its usage timestamp from null and that PHP consumes the next request in the same rate window.
- For reads, the two servers must agree on each response before timing starts. JSON object key order is ignored. The client also checks the expected project count or UUID. Every timed request must return HTTP 200 and the same body as its own preflight. A timeout, mismatch or non-200 stops the run. The separate [compatibility test](../tests/Feature/LaravelGoApiParityTest.php) covers denied requests and response headers.

| CSV endpoint | Request | Fixture |
| --- | --- | --- |
| health | GET /api/v1/health | Migration readiness, no token |
| version | GET /api/v1/version | Small team's read token |
| projects | GET /api/v1/projects | Both team sizes |
| detail | GET /api/v1/projects/{uuid} | One project with one environment in each team |

### Phase 2 metadata and project updates

```bash
scripts/benchmark-laravel-go --phase2 > phase2-results.csv
```

This separate matrix uses 1, 2, 4 and 8 clients by default. It checks `team`, `teams`, `teams/current` and `tags` for the small team. Both teams exercise project environments, server resource summaries and project PATCH. Two runtimes give 80 rows per repetition. The team size is the number of projects, independent of the number of resources on the server.

The write test enables project updates on synthetic records and supplies a write token. Each client alternates names on its own project. After warmup and measurement, the runner checks the stored names, timestamps, audit counts and cache eviction. The Go writer uses Laravel Go crypt with the same disposable application key as PHP. Use `scripts/benchmark-laravel-go --phase2 --patch-only` for the 16 write measurements alone. The matrix checks successful updates. Denials and decrypted audit contents have separate compatibility tests.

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

CPU and memory use [cgroup v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) per application container. These exclude Nginx, Redis, PostgreSQL, the load generator and background jobs. The results describe these two implementations on this host. Only the original baseline used Go process-local limits without token writes. Current runs enable shared request effects. The timed requests all succeed, so the results exclude PHP CLI audit logging and queue dispatch on failures. Keep PHP in charge of production until [the migration gates](laravel-go-roadmap.md) pass.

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

Throughput for Go was 33.4 times the PHP throughput on the smaller list and 11.1 times on the larger one. Both results include differences in database work, connection management and request bookkeeping. Treat them as a baseline for this pilot. The comparison below repeats the matrix with shared token tracking and rate limits.

## Phase 1 with shared request effects

[All 48 measurements](benchmarks/laravel-go-phase-1-compatibility.csv) · [Measured revision](https://github.com/coollabsio/coolify/commit/0957f98922b738d9c8e90462ba7c7292cb0b78ec) · 2026-12-23

One default run on the same shared host completed 964,252 timed requests. Every response passed validation. The preflight verified token usage, a shared Redis window and PHP-FPM 8.4.29 with OPcache. PHP now specifies the same ascending ID order as Go for projects and nested environments.

### Project list at 50 concurrent clients

| Projects | Runtime | Baseline requests/s | New requests/s | New p95 ms | New p99 ms | New peak MiB | New SQL calls/request |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 10 | PHP | 400 | 433 | 150.3 | 197.8 | 101.6 | 7.01 |
| 10 | Go | 13,352 | 14,374 | 6.3 | 8.9 | 27.7 | 3.00 |
| 1,000 | PHP | 141 | 217 | 277.7 | 298.8 | 192.0 | 7.01 |
| 1,000 | Go | 1,565 | 3,535 | 25.8 | 33.0 | 50.2 | 3.00 |

Go handled 33.2 times the PHP throughput for 10 projects and 16.3 times for 1,000 projects. The large-list Go container used 5.29 CPU cores on average, up from 2.93. PHP used 8.30, up from 5.40. Peak Go memory rose from 15.5 to 27.7 MiB for the small list and from 36.1 to 50.2 MiB for the large list.

Host load and CPU use varied between runs. The difference from baseline cannot isolate the cost of the new behavior. Each team also reuses one token, so most requests can skip the timestamp update within a second. Repeat on an idle host with fixed CPU limits and a wider mix of tokens before estimating production capacity.

## Phase 2 comparison

The [80 measurements](benchmarks/laravel-go-phase-2.csv) use [the Phase 2 benchmark revision](https://github.com/coollabsio/coolify/commit/045447c8c9d23e845240ca9bccef8bc5d18a42be) and the default `--phase2` matrix. Go completed more requests per second in all 32 read pairs and fewer in all eight PATCH pairs. This is one run on a host shared with builds, tests and a VM. Use an idle host and multiple repetitions before setting performance budgets.

At eight clients with 1,000 projects, the server summary read completed about nine times as many requests per second in Go. Audited updates took much longer. That revision started PHP CLI for each change and allowed two concurrent PHP processes. The test measures the entire path, so it cannot isolate the cost of the bridge. The [follow-up comparison](#project-writes-with-native-laravel-go-encryption) measures the change after removing that bridge.

| Request | PHP requests/s | Go requests/s | PHP p95 ms | Go p95 ms |
| --- | ---: | ---: | ---: | ---: |
| Project environments | 169.52 | 1088.98 | 78.22 | 23.68 |
| Server resources | 86.31 | 789.39 | 143.46 | 45.41 |
| Project PATCH | 145.24 | 7.09 | 85.34 | 1233.39 |

## Project writes with native Laravel Go encryption

Run `scripts/benchmark-laravel-go --phase2 --patch-only` for the focused comparison. The same load generator measured [the original writer](https://github.com/coollabsio/coolify/commit/a8ef0b32e950d3fe5449b4e92d9990b272f144a9) and [the native writer](https://github.com/coollabsio/coolify/commit/8184ec1b453f788547f9d226e00405edb6cee782) in separate disposable environments on the same host. The original started PHP CLI for each audit entry. The new writer uses Laravel Go crypt in process. The PHP implementation also gained redaction on audit names and descriptions. The benchmark alternates two ordinary project names.

Each revision had one run with one second of warmup and five seconds of measurement per row, plus drain time. The [before CSV](benchmarks/laravel-go-patch-before.csv) and [after CSV](benchmarks/laravel-go-patch-after.csv) include PHP-FPM measurements from both runs. The table shows requests per second and uses the PHP results from the second run.

| Projects | Clients | Go with PHP CLI | Go with native encryption | PHP-FPM |
| ---: | ---: | ---: | ---: | ---: |
| 10 | 1 | 4.50 | 346.11 | 33.74 |
| 10 | 2 | 7.49 | 677.18 | 56.89 |
| 10 | 4 | 8.11 | 902.92 | 133.36 |
| 10 | 8 | 8.43 | 797.27 | 238.23 |
| 1,000 | 1 | 4.20 | 410.16 | 43.69 |
| 1,000 | 2 | 8.61 | 892.36 | 89.13 |
| 1,000 | 4 | 8.69 | 1041.72 | 152.12 |
| 1,000 | 8 | 8.38 | 894.39 | 221.57 |

At 1,000 projects and eight clients, Go p95 latency fell from 1,103.31 ms to 23.45 ms. PHP p95 was 58.78 ms. Sampled peak memory for the Go container fell from 118.4 MiB to 17.0 MiB. The native writer reached its highest throughput at four clients in both datasets. Each client updated a separate project. These short runs on a shared host do not measure contention on a single project, denied requests or other write endpoints. Repeat the matrix on an idle host before setting rollout targets.

# PHP-FPM and Laravel Go API benchmark

Use [scripts/benchmark-laravel-go](../scripts/benchmark-laravel-go) to compare the current PHP API with the [Go pilot](../backend/README.md). Nothing is sent to a running Coolify installation. Both backends come from the same **committed HEAD**. The measurement tools come from the working tree. Commit backend changes before measuring them.

## Run

Use a local Linux Docker daemon with cgroup v2, Python 3, Git, tar, Go 1.27.5 and Composer with PHP compatible with composer.lock. The first run downloads images and dependencies. Docker Desktop and remote daemons do not expose the required local container counters. The test can saturate the host. Use an idle machine for comparisons.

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

## Real installation

These numbers compare the two runtimes in the [disposable VM of the upgrade test](upgrade-test.md), with one database and one set of limits. They come from an image that had both runtimes, which Coolify does not build anymore. The tools are in the Git history up to commit `de38fd45b8`. In the Go runs, Go served the API, the pages, the webhooks and MCP, and it ran the jobs and the schedule.

**Go answers API requests, pages and short jobs faster and with less CPU time. Jobs that wait for SSH and Docker have the same throughput. The image with both runtimes needed about 40 MiB more memory, because the PHP processes kept running.**

### Method

- **Commit:** [be37596ff0](https://github.com/coollabsio/coolify/commit/be37596ff04ed57ea7af2dfc4f1faae00a569965), 2026-12-25. The application page was measured again in a separate block on [b8a9599d02](https://github.com/coollabsio/coolify/commit/b8a9599d02), after a fix for that page.
- **Machine:** a KVM guest with 3 virtual CPUs and 5 GiB of memory, on a desktop PC with an Intel Core i5-12400F. Everything runs in this guest: Coolify, PostgreSQL 15, Redis 7, Traefik, Sentinel and the deployed containers. The load generator runs on the host.
- **Order:** PHP, Go, PHP, Go, five runs for each runtime. Each run starts with a new Coolify container. The other test lane on the PC was stopped. A development VM and the containers of the desktop stayed on.
- **Load:** 1 or 8 clients, and each sends the next request when it has the last answer. Three seconds of warmup, then eight seconds of measurement. The fixture has 101 projects and one deployed application.
- **Checks:** a wrong status or body stops the run. The writes are read back, each webhook must arrive, and each task must end with its output. No run stopped.
- **PHP settings:** as shipped, with OPcache and cached config, routes, events and views. PHP-FPM can start 20 processes. Horizon and the Go worker both run 4 jobs at a time.
- **Raw numbers:** [all workloads](benchmarks/laravel-go-installation.csv) and [the application page](benchmarks/laravel-go-installation-application-page.csv).

At that commit, these commands ran the measurement:

```bash
UPGRADE_TEST_CPUS=3 UPGRADE_TEST_MEMORY=5120 scripts/upgrade-test reset
scripts/upgrade-test run mixed
scripts/upgrade-test routes off svelte && scripts/upgrade-test bench php 1
scripts/upgrade-test routes all svelte && scripts/upgrade-test bench go 1
```

### Results

Each cell is the median of five runs, with the lowest and the highest run in parentheses.

| Request | Clients | Runtime | Per second | p50 ms | p95 ms | CPU ms of the container for each |
| --- | ---: | --- | ---: | ---: | ---: | ---: |
| API: list of projects | 1 | PHP | 43.6 (42.4 to 45.2) | 21.1 (21.0 to 21.7) | 25.6 (23.7 to 27.1) | 14.7 (14.3 to 20.7) |
| API: list of projects | 1 | Go | 1,141 (1,050 to 1,164) | 0.8 (0.8 to 0.8) | 1.0 (1.0 to 1.1) | 0.5 (0.5 to 0.5) |
| API: list of projects | 8 | PHP | 122 (116 to 123) | 65.6 (64.8 to 65.8) | 87.5 (86.7 to 91.9) | 14.6 (14.6 to 14.7) |
| API: list of projects | 8 | Go | 3,016 (2,758 to 3,084) | 2.4 (2.4 to 2.4) | 3.9 (3.8 to 4.0) | 0.4 (0.4 to 0.4) |
| API: one application | 1 | PHP | 28.4 (26.4 to 28.6) | 33.2 (32.8 to 33.2) | 38.8 (37.9 to 42.9) | 18.4 (18.2 to 25.9) |
| API: one application | 1 | Go | 404 (375 to 435) | 2.3 (2.1 to 2.3) | 2.9 (2.7 to 3.0) | 1.1 (1.0 to 1.2) |
| API: one application | 8 | PHP | 77.2 (71.2 to 79.2) | 103 (101 to 112) | 138 (137 to 157) | 18.7 (18.5 to 22.9) |
| API: one application | 8 | Go | 1,035 (962 to 1,146) | 7.3 (6.7 to 7.3) | 10.7 (9.7 to 11.2) | 0.9 (0.9 to 1.0) |
| API: rename a project | 1 | PHP | 38.1 (36.7 to 38.9) | 25.7 (25.4 to 26.0) | 29.4 (27.6 to 30.3) | 14.5 (14.2 to 20.0) |
| API: rename a project | 1 | Go | 460 (453 to 486) | 2.0 (2.0 to 2.1) | 2.5 (2.4 to 2.5) | 0.7 (0.7 to 0.8) |
| API: rename a project | 8 | PHP | 106 (105 to 110) | 72.8 (72.3 to 74.6) | 94.4 (93.0 to 95.5) | 14.8 (14.8 to 14.9) |
| API: rename a project | 8 | Go | 2,065 (1,972 to 2,155) | 3.7 (3.7 to 3.8) | 5.2 (5.0 to 5.5) | 0.4 (0.4 to 0.5) |
| Page: projects | 1 | PHP | 6.7 (6.6 to 7.0) | 143 (141 to 144) | 169 (156 to 177) | 94.3 (93.3 to 95.4) |
| Page: projects | 1 | Go | 129 (126 to 132) | 7.2 (7.1 to 7.4) | 8.9 (8.7 to 9.3) | 5.0 (4.9 to 5.6) |
| Page: projects | 8 | PHP | 17.0 (15.8 to 17.4) | 461 (448 to 495) | 590 (583 to 680) | 106 (106 to 118) |
| Page: projects | 8 | Go | 342 (337 to 362) | 22.1 (21.7 to 22.2) | 29.8 (28.9 to 30.2) | 4.6 (4.5 to 4.6) |
| Page: application | 1 | PHP | 10.3 (10.2 to 10.4) | 92.1 (91.0 to 93.6) | 104 (100 to 105) | 53.5 (53.2 to 54.5) |
| Page: application | 1 | Go | 78.0 (77.5 to 78.5) | 12.1 (12.0 to 12.2) | 14.2 (14.0 to 14.3) | 9.3 (9.2 to 9.4) |
| Page: application | 8 | PHP | 27.8 (27.5 to 28.2) | 282 (275 to 288) | 387 (370 to 396) | 58.3 (58.1 to 59.0) |
| Page: application | 8 | Go | 185 (180 to 188) | 40.3 (40.1 to 41.5) | 55.4 (51.2 to 57.1) | 9.0 (8.6 to 9.3) |

| Work | PHP | Go |
| --- | ---: | ---: |
| Webhook jobs per second | 475 (411 to 546) | 2,247 (2,105 to 2,311) |
| CPU ms for each webhook job | 3.4 (3.1 to 3.6) | 0.5 (0.5 to 0.5) |
| Scheduled tasks per second | 9.3 (8.3 to 9.8) | 9.1 (8.8 to 10.8) |
| CPU ms for each scheduled task | 85.2 (84.8 to 86.6) | 53.2 (52.6 to 53.5) |
| Deployment of Nginx, seconds | 10.6 (10.5 to 10.7) | 8.2 (8.1 to 8.6) |
| CPU ms for the deployment | 2,750 (2,621 to 2,896) | 821 (813 to 833) |
| CPU of the container at rest, % of one CPU | 3.3 (3.2 to 3.4) | 1.8 (1.8 to 1.9) |
| Memory of the container at rest, MiB | 439 (431 to 539) | 477 (471 to 480) |
| Memory after the webhook jobs, MiB | 634 (484 to 709) | 511 (504 to 519) |

### What limits each number

- **PHP requests with 8 clients:** the CPU of the guest, 280 to 290% of 300%.
- **Go reads and pages with 8 clients:** also mostly the CPU of the guest, 246 to 267%. PostgreSQL and Nginx use a large part of it. Go writes use 210%, and their limit was not examined.
- **Webhook jobs in Go:** the receiver, a small Python server in the same guest, can be the limit. Read this rate as "at least". It counts the middle 80% of 2,000 jobs.
- **Scheduled tasks and the deployment:** SSH and Docker.
- **The load generator:** a static file reaches about 28,000 answers per second with 8 clients, far above every other row.

### Where Go is not faster

- **Scheduled tasks:** 9.1 jobs per second against 9.3, which is no measurable difference. Go uses 38% less CPU time for each one.
- **Memory:** the container needs 477 MiB at rest in the Go runs, and 439 MiB in the PHP runs. The three Go programs add about 120 MiB of resident memory. Horizon, PHP-FPM, Reverb and the PHP schedule stay on as the fallback, so the numbers do not show what an installation without PHP needs. One PHP run had 539 MiB at rest, because it caught a running schedule command.
- **Static files:** Nginx serves them in both runs. The Go runs were 7 to 8% slower, and the whole guest used more CPU time. They had `COOLIFY_GO_ROUTE_LOG=true`, which writes a log line for each request. The cost of the log was not measured alone.
- **The deployment:** 8.2 s against 10.6 s for a prebuilt Nginx image. Most deployments build an image, and that part does not change.

### What the numbers do not prove

- They come from one PC, one guest size and a small database. They say nothing about Coolify Cloud, many servers, many teams or a long run.
- All clients use one token or one session, so most requests skip the update of the token.
- They cover two API reads, one API write, two pages, two job types and one deployment. Other routes can behave differently.
- The Livewire pages always run in PHP. The pages in the table are the Svelte pages of both runtimes.
- The Go worker took its jobs from a queue that a test script filled, so the cost of starting a job is not included.

### Two defects that the load found

- The Go services kept at most two idle database connections. With 8 clients, almost every query opened a new PostgreSQL session. The project list gave 852 answers per second with 8 clients, and about 3,900 after the fix ([cbaf600a1f](https://github.com/coollabsio/coolify/commit/cbaf600a1f)). These are single short runs, the first with 4 and the second with 3 virtual CPUs.
- Each view of an application page locked the settings of the application, so parallel views waited for each other. The page gave 115 answers per second with 8 clients (110 to 121), and 185 (180 to 188) after the fix ([b8a9599d02](https://github.com/coollabsio/coolify/commit/b8a9599d02)). Both are medians of five runs.

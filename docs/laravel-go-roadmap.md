# Coolify backend migration to Go

The goal is to replace the PHP backend with Go in small steps, with the same behavior for users, API clients and servers. The [module guide](../backend/README.md) has the settings and the test commands. The first audit and plan stay in the Git history: `git show 9e51eeff06:docs/laravel-go-roadmap.md`.

## Pilot status

Coolify has two images. The published image has only PHP. The [`go` image](../backend/README.md#the-image-without-php) has no PHP and no Node, and serves everything except the Classic interface. It is not released: each push to `laravel-go` or `next` only publishes it [for tests](../RELEASE.md#go-images). Users who need the Classic interface stay on the PHP image. An installation changes the runtime with the image, not for a part of Coolify. An image with both runtimes existed until commit `de38fd45b8`.

| Part | In Go | Only in PHP |
| --- | --- | --- |
| [REST API](laravel-go-api.csv) | 400 of 400 operations. Only Go has 8 of them: the `/workers` routes, with their page and MCP tools. | |
| Jobs | 92 of 95. Three cleanups (`CleanupLivewireTemporaryUploads`, `CleanupStaleMultiplexedConnections`, `CleanupUnusedSshKeys`) run in the Go schedule, and nothing queues them. | |
| Schedule | All events except `horizon:snapshot`, which only stores metrics of Horizon | |
| Webhooks and MCP | The deliveries of Git providers, GitHub runners and Stripe, and all MCP tools and prompts | `resend/webhook`, a package route that does nothing in Coolify |
| Svelte interface | All pages, forms and redirects, also the pages of Coolify Cloud | |
| Routes of PHP packages | | 26 routes of Horizon, Livewire and Sanctum, and the files of Livewire |
| Compose files | All values of `compose_parsing_version`, 1 to 5 | |
| Classic interface | | All of it (Livewire) |
| Maintenance mode | All answers, the bypass and the error pages | |
| Realtime and terminal | Both WebSocket servers | |
| Database schema, install and upgrade commands | All of it | |

[Without PHP](../backend/README.md#run-without-php), Go answers all requests and runs all jobs. The Go programs can still give work back to PHP when `COOLIFY_GO_ONLY` is off. Only the comparisons use this.

These tests count the routes and jobs, and fail when one loses its Go handler.

```bash
(cd backend && go test -v -count=1 -run '^(TestRouteInventory|TestLiveJobCoverage|TestWebRouteInventory)$' ./bootstrap/... ./cmd/coolify)
```

A registered route only shows that Go can answer. The comparisons show that the answer is the same as in PHP. Until now they ran only on a developer computer. The [Laravel Go workflow](../.github/workflows/laravel-go.yaml) runs them each night on `next`, after its file is on `main`. A pull request checks only Go.

## Limits of the evidence

- The comparisons use synthetic data, and recorded replies in place of servers and providers. They do not prove that a real provider or server accepts a command.
- The [disposable VM test](upgrade-test.md#test-the-image-without-php) covers a real installation on AMD64 with the image without PHP: the upgrade, a deployment, a service, a database backup and its restore, a scheduled task, a webhook, an MCP call and the way back to PHP. The [measurements](laravel-go-benchmark.md#real-installation) come from the same VM. The test is older than the single program and the new migrations of `eb122b3b1d`. Nothing has run on ARM64 or in the cloud.
- The cases cover the options that their files name. An option without a case can differ.
- [Open findings](laravel-go-open-findings.md) lists known problems, copied code and missing proof.

## Who owns what

| Resource | Rule |
| --- | --- |
| PostgreSQL | PHP migrates the schema, and `coolify migrate` does it in the image without PHP. Go writes the same rows, with the same audit events and encryption. Never renumber the rows with the ID 0. |
| Requests | One runtime serves a request. Never send a write to PHP after Go returned an unknown result. |
| Sessions, tokens, limits, locks, cache keys | Both runtimes read and write the same values, so users stay signed in when the image changes. |
| Queues | Horizon and the Go worker have separate queues. A job runs in one of them. The Go worker takes the jobs of Horizon at its start. After a change to the PHP image, the waiting Go jobs do not run. |
| Schedule | One lock for each event and minute |

## Before Go serves customers

| Step | Needed proof |
| --- | --- |
| 1. Test instances | All comparisons pass on the released commit, and the test in the VM passes again. A second person reviews the authorization of each area, and the areas that the [security review](laravel-go-open-findings.md#security) did not cover. |
| 2. Opt-in for self-hosted users | A real server transfer with Go, and real accounts of the Git, DNS, cloud and sign-in providers. A published `go` image, an installer and an updater that keep the image of the installation, and an upgrade between two `go` images. A run on ARM64. |
| 3. Cloud | Billing, limits and worker load under real traffic, with an agreed error and memory budget |
| 4. Go by default | Results of steps 2 and 3, and instructions for the way back. A decision about how long this way stays open, and the work [before the PHP code goes](laravel-go-open-findings.md#before-the-php-code-goes). |

Stop and [go back to the PHP image](../backend/README.md#the-image-without-php) when a permission, a team boundary, a stored value or a side effect differs, or when a restore fails.

## Planned: replace Nginx in the image without PHP

Status: planned, not started. No release needs it. Nginx stays in the PHP image, and in the static sites and public database proxies on the servers of users.

In the `go` image, Nginx only serves the files of `public/`, compresses, sets three security headers, blocks private paths, forwards the WebSockets and shows the page "Coolify is starting" ([`nginx.conf`](../docker/production/go/nginx.conf)). Go can do this without the extra process and the extra connection for each request. The image gets only about 1.2 MB smaller. The effect on speed is not measured.

**Design:** `coolify start` opens port 8080 and gives the socket to `coolify server`, which then accepts the connections itself. While no server is ready, `coolify start` answers with the start page. A reverse proxy inside `coolify start` is simpler, but keeps the extra connection. Caddy as a library adds many dependencies for features that Coolify does not use here.

| Step | Work | Needed proof |
| --- | --- | --- |
| 1 | HTTP tests of the current behavior: headers, blocked paths, compression, WebSockets, the 2 GiB limit, the health check and the start page | They pass with Nginx |
| 2 | The Go front: static files, compression, headers, `/app/` and `/terminal/ws` | The same tests pass with Go |
| 3 | The socket handover, with a signal when the server is ready | Tests of a start, a crash, a restart and `docker stop` |
| 4 | Remove Nginx from the `go` target, `docker/development/go/start.sh` and the backend guide | `scripts/upgrade-test run go` and `rollback` pass, and speed and memory are compared with Nginx |

Rules for the change:

- **Client address:** remove `ingress.Peer` and the header `X-Coolify-Peer` in the same change. Only Nginx may set this header, so a server on a public port must not read it.
- **Realtime:** serve only `/app/` on port 8080, never the `/apps/` routes.
- **Slow clients:** Nginx buffers requests and answers, and the Go servers have short time limits. Form uploads already extend them. Check large downloads and the import of a server.
- **Streams:** compression must not hold back live output or the answers of MCP.
- **Files:** keep requests inside `public/` with `os.Root`, and keep the blocked paths of `nginx.conf`.
- **Cache:** the files in `public/build` have a hash in their names, so they can get a long `Cache-Control`. Nginx does not set one.

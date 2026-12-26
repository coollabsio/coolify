# Coolify backend migration to Go

The goal is to replace the PHP backend with Go in small steps, with the same behavior for users, API clients and servers. The [module guide](../backend/README.md) has the settings and the test commands. The first audit and plan stay in the Git history: `git show 9e51eeff06:docs/laravel-go-roadmap.md`.

## Pilot status

PHP serves all traffic in the published image. In the optional mixed image, the operator can give Go the API, the web pages, the webhooks, MCP, the jobs and the schedule, each on its own. The optional [`go` image](../backend/README.md#the-image-without-php) has no PHP and no Node, and serves everything except the Classic interface.

| Part | In Go | Only in PHP |
| --- | --- | --- |
| [REST API](laravel-go-api.csv) | 395 of 395 operations | |
| Jobs | 92 of 95. Three cleanups (`CleanupLivewireTemporaryUploads`, `CleanupStaleMultiplexedConnections`, `CleanupUnusedSshKeys`) run in the Go schedule, and nothing queues them. | |
| Schedule | All events except `horizon:snapshot`, which only stores metrics of Horizon | |
| Webhooks and MCP | The deliveries of Git providers, GitHub runners and Stripe, and all MCP tools and prompts | `resend/webhook`, a package route that does nothing in Coolify |
| Svelte interface | All pages, forms and redirects, also the pages of Coolify Cloud | |
| Routes of PHP packages | | 26 routes of Horizon, Livewire and Sanctum, and the files of Livewire |
| Compose files | All values of `compose_parsing_version`, 1 to 5 | |
| Classic interface | | All of it (Livewire) |
| Maintenance mode | All answers, the bypass and the error pages | |
| Realtime and terminal | Both WebSocket servers. The mixed image uses Reverb and the Node terminal server. | |
| Database schema, install and upgrade commands | All of it. The mixed image uses PHP. | |

Go recognizes the work that only PHP can do before it changes something. Nginx then sends the request to PHP, and the worker gives the job to Horizon. [Without PHP](../backend/README.md#run-without-php), Go answers all requests and runs all jobs.

These tests count the routes and jobs, and fail when one loses its Go handler.

```bash
(cd backend && go test -v -count=1 -run '^(TestRouteInventory|TestLiveJobCoverage|TestWebRouteInventory)$' ./bootstrap/... ./cmd/worker)
```

A registered route only shows that Go can answer. The comparisons show that the answer is the same as in PHP. They run in the [Laravel Go workflow](../.github/workflows/laravel-go.yaml).

## Limits of the evidence

- The comparisons use synthetic data, and recorded replies in place of servers and providers. They do not prove that a real provider or server accepts a command.
- The [disposable VM test](upgrade-test.md#test-the-laravel-go-pilot-and-recover-the-php-image) covers a real installation on AMD64, with the mixed image and with the image without PHP: the upgrade, a deployment, a service, a database backup and its restore, a scheduled task, a webhook, an MCP call and the way back to PHP. The [measurements](laravel-go-benchmark.md#real-installation) come from the same VM. Nothing has run on ARM64 or in the cloud.
- The cases cover the options that their files name. An option without a case can differ.

## Who owns what

| Resource | Rule |
| --- | --- |
| PostgreSQL | PHP migrates the schema, and `coolify migrate` does it in the image without PHP. Go writes the same rows, with the same audit events and encryption. Never renumber the rows with the ID 0. |
| Requests | One runtime serves a request. Never send a write to PHP after Go returned an unknown result. |
| Sessions, tokens, limits, locks, cache keys | Both runtimes read and write the same values, so a user can move between them. |
| Queues | Horizon and the Go worker have separate queues. A job runs in one of them. When the Go worker is off, Horizon gets the jobs that are left. |
| Schedule | One lock for each event and minute. PHP takes over when the Go scheduler stops. |

## Before Go serves customers

| Step | Needed proof |
| --- | --- |
| 1. Test instances | All comparisons pass on the released commit. A second person reviews the authorization of each area. |
| 2. Opt-in for self-hosted users | A real server transfer with Go, and real accounts of the Git, DNS and cloud providers. An upgrade between two mixed images. A run on ARM64. |
| 3. Cloud | Billing, limits and worker load under real traffic, with an agreed error and memory budget |
| 4. Go by default | Results of steps 2 and 3, and instructions for the way back |
| 5. Without PHP | A decision about the Classic interface, which the `go` image does not have, and a published image |

Stop and give the route back to PHP when a permission, a team boundary, a stored value or a side effect differs, or when a restore fails.

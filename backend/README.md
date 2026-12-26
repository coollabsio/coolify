# Coolify in Go

This module is a Go port of Coolify's PHP backend. It uses the [Laravel for Go](https://github.com/laravel/go-framework/tree/v0.5.0) router and HTTP kernel, and reads PostgreSQL through pgx. PHP is the reference: Go must give the same answers, rows, jobs, commands and requests.

PHP serves all traffic in the published image. Go runs in two other targets of the Dockerfile: `mixed`, where a setting turns each part on, and [`go`](#the-image-without-php), which has no PHP. The [roadmap](../docs/laravel-go-roadmap.md#pilot-status) has the coverage and the open work.

| Program | Work | Guide |
| --- | --- | --- |
| `.` | REST API, webhooks and MCP | [apiwrite](internal/apiwrite/README.md), [remote](internal/remote/README.md) |
| `cmd/web` | Signed-in pages of the Svelte interface | [websession](internal/websession/README.md) |
| `cmd/worker` | Queued jobs and the schedule | [live](internal/live/README.md) |
| `cmd/coolify` | Schema, start, realtime server, terminal server and the operator commands (`coolify list`) | |
| `cmd/web-projects` | Reads the Svelte project list for PHP (`COOLIFY_GO_WEB_PROJECTS`) | |
| `cmd/maintenance`, `cmd/jobs` | Synthetic checks that never run on an installation | [jobs](cmd/jobs/README.md) |

## Find the code

The layout follows [Laravel for Go](https://laravel.com/go/docs/structure.md).

| Directory | Contents |
| --- | --- |
| `routes/` | `api.go`, `webhooks.go`, `mcp.go` and `web/web.go` list each route with its handler. The method of the API router tells which checks and which setting a route has. The checks of a web route come from `bootstrap/web/generated.json`. |
| `handlers/api/<resource>/`, `handlers/web/<resource>/`, `handlers/webhooks/` | The answer to a request |
| `bootstrap/` | Reads the settings, connects the parts and starts the API program. `bootstrap/web/` does this for the web program, so the API program does not contain the pages. |
| `internal/` | Domain code and infrastructure |
| `cmd/`, `main.go` | The programs, with their flags |

`internal/` does not import `handlers/`, `routes/` or `bootstrap/`, and `handlers/` does not import `routes/` or `bootstrap/`. `TestLayers` checks this. A handler package has no `init()`.

## Turn Go on in the mixed image

The `mixed` target of `docker/production/Dockerfile` has PHP and all Go programs. It starts Go only with these settings. Restart the container after a change.

| Setting | Value |
| --- | --- |
| `COOLIFY_GO_ROUTES` | Requests that Nginx sends to Go: `api`, `web`, `webhooks`, `mcp` (comma-separated) or `all` |
| `COOLIFY_GO_JOBS` | Jobs that the Go worker runs: class names, `Notifications`, `Events` or `all`. The other jobs go to Horizon. |
| `COOLIFY_GO_SCHEDULER` | `true` starts the schedule in Go |
| `COOLIFY_GO_ROUTE_LOG` | `true` logs the runtime of each request |
| `COOLIFY_GO_MEMORY_LIMIT` | Soft memory limit of each program. The default is `512MiB` for the worker and `256MiB` for the others. |

The [guide of the worker](internal/live/README.md#run-the-worker) has the settings for its slots, its connections and its stop.

When Go has no handler for a request, it changes nothing and PHP serves the request. To go back to PHP, remove the settings and restart the container. The worker then gives its waiting jobs to Horizon, and a delayed job when it is due, which can take minutes. Do this before you change to an image without Go, which cannot read these jobs. Change the image when `docker exec coolify pgrep -f 'coolify-go-worker -hand-back'` prints nothing. The data needs no change, because both runtimes use the same tables, sessions, cache keys and locks.

## Run without PHP

`COOLIFY_GO_ONLY=true` says that the installation has no PHP. Set it for all Go programs. They then never give work back:

- The web server and the API answer each path. A path that Go does not have gets 404, also the paths of the PHP packages (`/horizon`, `/livewire`, `/sanctum/csrf-cookie`, `/resend/webhook`).
- The worker takes all classes, and `COOLIFY_GO_JOBS` has no effect. At its start it also takes the jobs that wait in Horizon (ready, delayed and reserved), after Horizon of the old container stopped. `coolify-go-worker -import` does this once. A job that Go cannot read goes to the failed jobs.
- `SESSION_DRIVER`, `SESSION_ENCRYPT`, `SESSION_SERIALIZATION` and `ASSET_URL` have no effect. Go writes a line to the log when one has another value than the default.
- Work that needs PHP is a defect. The program logs a line that starts with `no php:`, answers 500 or fails the job, and never answers 501.

`Settings` > `Workers`, `/api/v1/workers/failed-jobs` and the MCP tool `manage_failed_jobs` show the failed jobs, retry them and delete them. The same work from the shell is `coolify queue:failed`, `queue:retry` and `queue:forget`.

## The image without PHP

The `go` target of `docker/production/Dockerfile` replaces the production image: the same container name, port 8080, volumes, user (`www-data`, 9999), health check and `.env` file. It is not published.

`tini` starts `coolify start`, which runs these steps and then supervises the services:

1. Start Nginx. It answers `502` with the page "Coolify is starting" until Go listens.
2. Wait for PostgreSQL and Redis, and run `coolify migrate`. A step that fails writes an `ERROR` line to the log and the start goes on, so that people can sign in and find the reason.
3. Run `coolify start:seeder`. When the instance settings exist, start the API (8081), the web server (8082), the realtime server (6001) and the terminal server (6002) at the same time.
4. Run `coolify app:init`, then start the worker, which also has the schedule.

- A service that ends starts again after one second. It reads `.env` again, so `docker exec coolify coolify-go-worker -terminate` applies a change for the worker after its running jobs. The variables of the container win over `.env`.
- `HORIZON_ENABLED=false` and `SCHEDULER_ENABLED=false` set the role of a Cloud node, as in the PHP image. With both, no worker starts. With only the first, the worker runs the schedule and no jobs.
- `docker stop` ends the servers after 7 seconds at most and gives running jobs `COOLIFY_GO_WORKER_GRACE` seconds (5).
- Nginx serves the static files, compresses, sets the security headers, limits the body to 2 GiB and keeps uploads in a file until Go reads them. The Go servers have short read timeouts and rely on that.
- `/usr/local/bin/php` is a shell script, so that `docker exec coolify php artisan <command>` in existing scripts runs the same command of `coolify`.
- Before a change back to the PHP image, stop the container and run `coolify queue:hand-back` in a new one with the same settings. It gives the waiting jobs to Horizon. PHP cannot read them otherwise.

`scripts/test-go-image [image]` builds and checks this image. `scripts/test-laravel-go-image` checks the mixed image. The [upgrade test](../docs/upgrade-test.md#test-the-image-without-php) runs an upgrade, a rollback and a new installation in a VM.

## Compare Go with PHP

You need Go 1.27.5 with a C compiler, PHP with the PostgreSQL and Redis extensions, the Composer packages and Docker. Each script starts its own PostgreSQL 15 and Redis 7, uses only synthetic data, and removes both at the end.

| Script | Compares |
| --- | --- |
| `scripts/test-laravel-go` | Runs all Go tests with the race detector. Compares the first API routes, limits, blocks and audit events. |
| `scripts/test-laravel-go-extended [group...]` | All other `GET` routes of the API |
| `scripts/test-laravel-go-writes [area...]` | API routes that change something, webhooks and MCP tools |
| `scripts/test-laravel-go-live-jobs [area...]` | Jobs and actions. Also `handoff`, `scheduler`, `notifications` and `drain`, one for each run. |
| `scripts/test-laravel-go-commands [area...]` | The artisan commands that the program `coolify` has, and the generator of the service templates |
| `scripts/test-laravel-go-web [--core]` | Web pages and forms, and with `--core` only the sign-in and the session |
| `scripts/test-laravel-go-access` | The access rules of all routes without PHP: the authorization matrix, records of another team or outside a grant, no login, read-only access, the MCP server, and a team that requires 2FA |
| `scripts/test-laravel-go-remote` | SSH, SCP and HTTP calls |
| `scripts/test-laravel-go-git-source` | Access to Git providers |
| `scripts/test-laravel-go-transfer` | A server transfer in all four directions |
| `scripts/test-laravel-go-nodes [test]` | Nothing with PHP. It runs Go workers of several nodes on one queue, and stops some of them. |
| `scripts/compare-laravel-go-compose [part]` | The Compose parsers of all versions. It uses the PHP code of `HEAD`. |

- `LARAVEL_GO_COMPOSE_VERSION=2` before `writes`, `live-jobs` or `web` gives all applications and services this `compose_parsing_version`. A case that states the result of version 5 then fails in the PHP run.
- `writes`, `live-jobs` and `web` take `--shard=1/4` for the first of four parts. The [workflow](../.github/workflows/laravel-go.yaml) runs all scripts this way.
- To run a part of the web pages, use `--group=page-<file>` or `--filter='<name>'`.
- `COOLIFY_GO_ONLY=true scripts/test-laravel-go-web` runs the same scenarios as on an installation without PHP. A scenario fails when Go needs PHP.
- `LARAVEL_GO_FROM_HORIZON=1 scripts/test-laravel-go-live-jobs` lets PHP queue each job, and Go takes it from Horizon.
- `LARAVEL_GO_WEB_CLOUD=1 scripts/test-laravel-go-web` compares the pages of Coolify Cloud.
- Set `COOLIFY_TEST_CLI` to the path of a Coolify CLI to include it in `scripts/test-laravel-go`.
- `go test ./...` without `TEST_DATABASE_URL` and `TEST_REDIS_URL` skips the tests that need them.

Two runtimes that refuse the same request are equal too, so the harness fails a case that proves nothing:

- An API or job case must use each reply that it prepares for a server or a provider. Add `'optional' => true` to a reply that a success does not always need.
- A job that succeeds must change something. List the other cases in `idle` of the case file.
- A web scenario that PHP refuses completely must say so with `$browser->onlyRefusals()`, or have a line in `tests/Support/LaravelGoWeb/refusals.json`. The file also lists the unused replies. `UPDATE_LARAVEL_GO_WEB=1` writes it. Check each new line: the name of the case must say that it is refused.

## Run a program by hand

Use a disposable database that PHP migrated. The programs do not read `.env`, and they listen on loopback only.

```bash
cd backend
go run . --port 8081
```

| Variable | Meaning |
| --- | --- |
| `DATABASE_URL` | PostgreSQL. The API reads through read-only transactions. |
| `COOLIFY_CACHE_URL`, `COOLIFY_QUEUE_URL` | The Redis databases of Laravel's cache and queue |
| `REDIS_PREFIX`, `CACHE_PREFIX`, `HORIZON_PREFIX`, `APP_KEY` | The values of the PHP installation |
| `COOLIFY_ROOT` | The PHP application. The parent directory by default. |
| `COOLIFY_API_EFFECTS` | Token usage, shared limits, blocks and audit events, as in PHP. Without it, Go only reads. |
| `COOLIFY_EXTENDED_API` | All `GET` routes |
| `COOLIFY_PROJECT_WRITES`, `COOLIFY_API_WRITES` | The routes that change something. They need the two settings above. |
| `COOLIFY_GO_WEBHOOKS`, `COOLIFY_GO_MCP` | The webhooks and the MCP server |

`scripts/seed-laravel-go-dev --all` [checks the reads](../scripts/laravel-go-dev-support/README.md) against the development database of the branch. `scripts/benchmark-laravel-go` runs the [benchmark](../docs/laravel-go-benchmark.md).

## Intended differences

- Go returns `503` when it does not know the result of a commit. Read the record before you send the request again.
- For a route with a UUID in the path, Go uses this UUID. In some PHP routes a `uuid` in the body wins.
- Go changes a project and writes its audit event in one transaction. In PHP, the change stays when the audit event fails.
- Go does not repeat the order of a server at DigitalOcean or Vultr after a timeout or a server error, because the first order can have worked.
- When the database refuses a value, Go shows and stores the reason without the SQL statement.
- Go keeps the SSH host key that it saw during a failed claim of a server.
- Go looks up DNS records for each request. PHP keeps the answers for 60 seconds.
- For PuTTY and XML keys, and for curves outside the Go standard library, Go shows `Error loading private key` as the public key.
- The download of a backup answers `404 Backup not found.` for a backup that does not exist and for one that the user cannot see.
- The template page of a service shows the Compose files only to users with write access to the service.
- A refused Compose file of a service is never stored, also when the service has no configuration hash yet.
- A team that requires two-factor authentication is closed for a user without it, also while the session of the user has another team open. PHP checks only the team of the session.
- An application can only be removed from a server that it uses.
- A page that refuses a user with only a project grant does not list the storages, destinations or Git sources of the team.
- A user without a verified email address can only accept an invitation with its link, which has a token. The dashboard does not list it.
- A password reset through email verifies the address of an account that an invitation created, and writes the audit event of the verification.
- A `coolify.json` can add only references to shared variables that the user who applies it can read. The references in the saved values of a resource stay allowed. Production and preview values are compared separately.
- The MCP server shows the address of a Git repository without its credentials, and the configuration changes hide the address.
- The checks of a Compose file read a value with a YAML tag, for example `!override`, like the value without the tag.
- A preview that can come from a fork builds a Compose file only from paths inside the repository, also through symbolic links.
- Go writes an audit event for a wrong two-factor code.
- An OAuth callback with an old state does not end the sign-in that started last.
- The userinfo of an OIDC provider verifies an email address only for the same user and the same address.
- Go hides the value of a variable in logs also in the forms that shell quotes give it.
- A user without write access on the whole team cannot deploy, restart or roll back an application that builds on a build server of the team.
- A user without write access on the whole team cannot make an application need a build server of the team, also when another setting causes it: the build pack, the image name, a second server, another main server, a new application or a copy.
- When a member can change an application but has no write access on the whole team, a webhook deploys it on a build server only with build settings that a finished deployment used there before. Otherwise the deployment fails with the reason in its log, until a user with write access on the whole team deploys the application. Build settings include the image name and tag, and the variables that a build reads, also those of previews. Without an earlier deployment on a build server that stored them, the webhook deployment fails also.
- For the same applications, the deployment of a user stores the configuration in `configuration_snapshot` when it is queued. When the build settings differ at the start of the build on a build server, the deployment fails, and a user with write access on the whole team must deploy again.
- `configuration_snapshot` has `preview_build_hash`, a hash of the preview variables that a build reads. A snapshot without it approves nothing.
- A build-time variable that becomes a runtime variable needs a new build.
- A deployment that falls back to the deployment server clears its reserved `build_server_id`.
- The preview of a fork stops when Coolify cannot read the Compose file for its checks.
- `Redeploy all` of a tag shows the applications that were not deployed.
- An API token needs the `deploy` ability to create a `coolify.json` link with `auto_apply`, which is the default, or to turn `auto_apply` on.
- The realtime server does not start in production when `PUSHER_APP_SECRET` is empty or `coolify`. The installer and the upgrade script set a random value.
- Go answers `422` with the errors when a `coolify.json` link with an invalid stored file is resumed. PHP answers `500`.
- The scan settings of a team and a server open only for a user with access to the whole team.
- The import page of a database lists the S3 storages only for a user who can use the credentials of the team.
- The tags page of a resource offers a user without access to the whole team only the tags of resources that the user can see.
- The import of a server checks the imported values with the rules of the forms and the API, and names each value that must change on the source instance. PHP checks fewer values. Stored database credentials and the install, build and start commands stay as they are.

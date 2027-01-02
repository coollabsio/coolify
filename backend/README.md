# Coolify in Go

This module is a Go port of Coolify's PHP backend. It uses the [Laravel for Go](https://github.com/laravel/go-framework/tree/v0.7.0) router and HTTP kernel, and reads PostgreSQL through pgx. PHP is the reference: Go must give the same answers, rows, jobs, commands and requests.

The Dockerfile builds two images: the published PHP image, which has no Go, and [the image without PHP](#the-image-without-php), which has no PHP and only the Svelte interface. Users who need the Classic interface stay on the PHP image. The [roadmap](../docs/laravel-go-roadmap.md#pilot-status) has the coverage and the open work.

| Program | Work | Guide |
| --- | --- | --- |
| `cmd/coolify server` | All requests: the pages of the Svelte interface, the REST API, webhooks, MCP, the realtime server and the terminal server | [websession](internal/websession/README.md), [apiwrite](internal/apiwrite/README.md), [remote](internal/remote/README.md) |
| `cmd/coolify worker` | Queued jobs and the schedule | [live](internal/live/README.md) |
| `cmd/coolify` | Schema, start and the operator commands (`coolify list`). `api`, `web`, `realtime` and `terminal` run one part of the server alone, for tests. | |

## Find the code

The layout follows [Laravel for Go](https://laravel.com/go/docs/structure.md).

| Directory | Contents |
| --- | --- |
| `routes/` | `api.go`, `webhooks.go`, `mcp.go` and `web/web.go` list each route with its handler. The method of the API router tells which checks and which setting a route has. The checks of a web route come from `bootstrap/web/generated.json`, and from `routes.json` next to it for the routes that only Go has. |
| `handlers/api/<resource>/`, `handlers/web/<resource>/`, `handlers/webhooks/` | The answer to a request |
| `bootstrap/` | Reads the settings, connects the parts of the API. `bootstrap/web/` does this for the pages. |
| `models/` | The [typed models](models/README.md) of the tables. They read with SQL conditions, and `internal/apiwrite` writes them |
| `internal/` | Domain code and infrastructure |
| `cmd/` | The programs, with their flags |

`internal/` does not import `handlers/`, `routes/` or `bootstrap/`, and `handlers/` does not import `routes/` or `bootstrap/`. `TestLayers` checks this. A handler package has no `init()`.

## Settings

`internal/config` reads all settings. `settings.go` has the type `Settings`: the [configuration of Laravel Go](https://laravel.com/go/docs/configuration) with the defaults of Coolify, and the settings of Coolify itself. Other code calls `config.Get()`, for example `config.Get().Images.Registry`, and does not read environment variables. Do not call it in `init()` or for a package variable, because `main` loads the settings later.

- `config.Load()` is for the `coolify` command. It reads `.env` and computes the values that `config/*.php` computes, such as `DATABASE_URL` from `DB_HOST`.
- `config.Use(sections...)` is for the server and the worker, which `coolify start` gives the prepared environment. It returns the invalid values of the sections that the program needs.

## Run without PHP

`COOLIFY_GO_ONLY=true` says that the installation has no PHP. Set it for all Go programs. They then never give work back:

- The web server and the API answer each path. A path that Go does not have gets 404, also the paths of the PHP packages (`/horizon`, `/livewire`, `/sanctum/csrf-cookie`, `/resend/webhook`).
- The worker takes all classes, and `COOLIFY_GO_JOBS` has no effect. At its start it also takes the jobs that wait in Horizon (ready, delayed and reserved), after Horizon of the old container stopped. `coolify worker -import` does this once. A job that Go cannot read goes to the failed jobs.
- `SESSION_DRIVER` can be `database` (the default) or `redis`, and Go opens the sessions that PHP stored there. With another driver, Go uses the database and the users sign in again.
- `SESSION_ENCRYPT`, `SESSION_SERIALIZATION` and `ASSET_URL` have no effect. Go writes a line to the log when one of these settings, or the session driver, has a value that it does not support.
- Work that needs PHP is a defect. The program logs a line that starts with `no php:`, answers 500 or fails the job, and never answers 501.

Only Go has `Settings` > `Workers`, the API routes under `/api/v1/workers` and the MCP tools `list_workers`, `manage_workers` and `manage_failed_jobs`, because the PHP image has no Go worker. The web routes are in `bootstrap/web/routes.json`, the API documentation in `openapi.yaml`, and the MCP tools in `internal/mcp/server.json`.

`Settings` > `Workers`, `/api/v1/workers/failed-jobs` and the MCP tool `manage_failed_jobs` show the failed jobs and the full error of each one, retry them and delete them. The same work from the shell is `coolify queue:failed`, `queue:retry` and `queue:forget`.

## The image without PHP

The `go` target of `docker/production/Dockerfile` replaces the production image: the same container name, port 8080, volumes, user (`www-data`, 9999), health check and `.env` file. No release has it yet. Each push to `laravel-go` publishes it [for tests](../RELEASE.md#go-images) as `ghcr.io/coollabsio/coolify:go-<commit>`.

`tini` starts `coolify start`, which runs these steps and then supervises the services:

1. Start Nginx. It answers `502` with the page "Coolify is starting" until Go listens.
2. Wait for PostgreSQL and Redis, which an installation with SQLite does not have, and run `coolify migrate`. A step that fails writes an `ERROR` line to the log and the start goes on, so that people can sign in and find the reason.
3. Run `coolify start:seeder`. When the instance settings exist, start `coolify server`: the pages and the API (8081), the realtime server (6001) and the terminal server (6002).
4. Run `coolify app:init`, then start the worker, which also has the schedule.

Each line of `docker logs coolify` has the time, the name of the step or service, and the message. The names are `start` (`coolify start` itself), `migrate`, `seeder`, `init`, `nginx`, `server` and `worker`. `docker logs coolify 2>&1 | grep ' migrate '` shows only the migrations. The steps 1 to 3 in the log are the three commands above. The server starts during step 2, so its lines can come between its lines.

- A service that ends starts again after one second. It reads `.env` again, so `docker exec coolify coolify worker:terminate` applies a change for the worker after its running jobs. The variables of the container win over `.env`.
- `COOLIFY_GO_MEMORY_LIMIT` is the soft memory limit of the server and of the worker, `512MiB` by default. The [guide of the worker](internal/live/README.md#run-the-worker) has the settings for its slots, its connections and its stop.
- `WORKER_ENABLED=false` and `SCHEDULER_ENABLED=false` set the role of a Cloud node, as in the PHP image. With both, no worker starts. With only the first, the worker runs the schedule and no jobs.
- `docker stop` ends the server after 7 seconds at most and gives running jobs `WORKER_GRACE` seconds (5).
- Nginx serves the static files, compresses, sets the security headers, limits the body to 2 GiB and keeps uploads in a file until Go reads them. The Go servers have short read timeouts and rely on that.
- `/usr/local/bin/php` is a shell script, so that `docker exec coolify php artisan <command>` in existing scripts runs the same command of `coolify`.
- The worker replaces Horizon, so its commands are `worker:status`, `worker:list`, `worker:pause`, `worker:continue`, `worker:drain` and `worker:terminate`, and its variables start with `WORKER_`. The `horizon:*` names still work, and so do the [`HORIZON_*` variables that have a meaning in Go](internal/live/README.md#run-the-worker). `HORIZON_PREFIX` keeps its name, because it locates the queues of the real Horizon.
- A change back to the PHP image needs no other step, but PHP does not run the jobs that wait in the Go queues. Change the image when `Settings` > `Workers` shows no waiting jobs. If no Go worker runs for more than an hour, the next one moves the jobs that were left to the failed jobs, and does not run them.

- When the realtime or the terminal server cannot start, for example without `PUSHER_APP_SECRET`, the pages and the API still run, and the log has a `WARN` line. A crash of the server ends all four parts for about one second.
- An invalid `API_RATE_LIMIT`, `API_FAILED_REQUEST_RATE_LIMIT` or `LOG_AUDIT_DAYS` gives an `ERROR` line, and the default applies.

### With SQLite

The installer uses PostgreSQL. `DB_CONNECTION=sqlite` selects SQLite for a new installation, without the `coolify-db` and `coolify-redis` containers. Only the image without PHP supports it, and an installation cannot change its database later.

- The file is `/data/coolify/sqlite/coolify.sqlite`. `install.sh` writes `DB_CONNECTION` and `DB_DATABASE` to `.env`, and `upgrade.sh` then adds `docker-compose.sqlite.yml` and refuses an image with PHP.
- Do not copy the file while Coolify runs. `Settings` > `Backup` makes consistent copies with `coolify db:dump`, on the server and in S3.
- To restore a copy, run `docker exec -i coolify coolify db:restore < backup.gz && docker restart coolify`. It refuses a damaged copy and a copy with secrets of another `APP_KEY`, and keeps the database from before in `before-restore-<time>.sqlite`. Delete these files when you do not need them. All users must sign in again when their session is not in the copy.
- Two files in the same directory replace Redis: `queue.sqlite` has the queues, the locks and the state of the workers, and `cache.sqlite` has the cache and the limits. No backup contains them, and Coolify creates them again at the start when they are missing. Then the waiting jobs are lost. The settings `REDIS_*` and `SESSION_DRIVER` have no effect.
- `internal/runtimestore` runs the commands of the Redis client on these files. A new Lua script needs a second version in Go in `runtimestore.NewScript`, and a new command must be in `commands.go`, or it fails with SQLite.
- `internal/database` translates the PostgreSQL statements of Coolify to SQLite. After a new migration, `internal/schema/baseline` can write `internal/schema/sqlite.sql` again.

### Without web pages

`COOLIFY_HEADLESS=true` in `.env` runs Coolify without the web interface. The API, MCP, the webhooks of the Git providers, the jobs and the schedule work as before. Each page, also the sign-in and the registration, answers 404.

```bash
docker exec coolify coolify api:token ci --abilities=root --days=90
```

This command enables the API and prints a token of the root user. A new installation needs `ROOT_USERNAME`, `ROOT_USER_EMAIL` and `ROOT_USER_PASSWORD` in `.env`, because nobody can register in the browser.

- The realtime server still runs, because the health check of the container and the worker use it. The terminal server also runs, but it refuses every connection, because no page confirms the login.
- The steps that need a browser do not work: SSO, the redirects while you create or install a GitHub App or connect GitLab and Gitea, and the links in emails.
- Remove the variable and restart the container to get the pages back.

`scripts/test-go-image [image]` builds and checks this image. The [upgrade test](../docs/upgrade-test.md#test-the-image-without-php) runs an upgrade, a rollback and a new installation in a VM.

## Compare Go with PHP

You need Go 1.27.5 with a C compiler, PHP with the PostgreSQL and Redis extensions, the Composer packages and Docker. Each script starts its own PostgreSQL 15 and Redis 7, uses only synthetic data, and removes both at the end.

| Script | Compares |
| --- | --- |
| `scripts/test-laravel-go` | Runs all Go tests with the race detector. `internal/sqlcheck` lets PostgreSQL check the fixed SQL. Compares the first API routes, limits, blocks and audit events. |
| `scripts/test-laravel-go-extended [group...]` | All other `GET` routes of the API |
| `scripts/test-laravel-go-writes [area...]` | API routes that change something, webhooks and MCP tools |
| `scripts/test-laravel-go-live-jobs [area...]` | Jobs and actions. Also `handoff`, `scheduler`, `notifications` and `drain`, one for each run. |
| `scripts/test-laravel-go-commands [area...]` | The artisan commands that the program `coolify` has, and the generator of the service templates |
| `scripts/test-laravel-go-schema [release...]` | The migrations, on an empty database and on filled databases of older releases |
| `scripts/test-laravel-go-web [--core]` | Web pages and forms, and with `--core` only the sign-in and the session |
| `scripts/test-laravel-go-access` | The access rules of all routes without PHP: the authorization matrix, records of another team or outside a grant, no login, read-only access, the MCP server, and a team that requires 2FA |
| `scripts/test-laravel-go-remote` | SSH, SCP and HTTP calls |
| `scripts/test-laravel-go-git-source` | Access to Git providers |
| `scripts/test-laravel-go-transfer` | A server transfer in all four directions |
| `scripts/test-laravel-go-nodes [test]` | Nothing with PHP. It runs Go workers of several nodes on one queue, and stops some of them. |
| `scripts/compare-laravel-go-compose [part]` | The Compose parsers of all versions. It uses the PHP code of `HEAD`. |

- `LARAVEL_GO_COMPOSE_VERSION=2` before `writes`, `live-jobs` or `web` gives all applications and services this `compose_parsing_version`. A case that states the result of version 6 then fails in the PHP run.
- `writes`, `live-jobs` and `web` take `--shard=1/4` for the first of four parts. The [workflow](../.github/workflows/laravel-go.yaml) runs all scripts this way each night on `next`. A pull request that changes Go runs only the Go tests and the image check.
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
go run ./cmd/coolify api --port 8081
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

`scripts/seed-laravel-go-dev --all` [checks the reads](../scripts/laravel-go-dev-support/README.md) against the development database of the branch. The [benchmark results](../docs/laravel-go-benchmark.md) compare the speed of both runtimes.

## Intended differences

- Go returns `503` when it does not know the result of a commit. Read the record before you send the request again.
- For a route with a UUID in the path, Go uses this UUID. In some PHP routes a `uuid` in the body wins.
- Go changes a project and writes its audit event in one transaction. In PHP, the change stays when the audit event fails.
- When the Go worker runs the deployments, Go sends the job of a deployment again when no worker took it for 5 minutes. In PHP, a deployment whose job is lost stays in progress.
- After a deployment lost its worker or its application, Go also removes the helper container on the Coolify host and starts the deployments that wait there. PHP leaves out the server with the ID 0.
- Go ignores a line in the container list of a server that is no container, for example a warning. PHP then finds no containers, so a stop leaves them.
- Go selects the helper containers in the container list itself. PHP uses `jq` on the server.
- Go does not delete the configuration folder of a deleted resource whose UUID is not valid, and tells the team. PHP checks only the UUID of an application and tells nobody.
- When the import of a database backup cannot start, Go keeps the upload for the next try and deletes a part of the file on the server.
- When the upload of a backup to S3 works and the delete of the local file fails, the execution says so and keeps the file name. PHP records the file as deleted.
- Go refuses an answer of a provider with more than 8 MiB or 500 000 JSON values. The API and the pages then answer `502` with the reason.
- When the partial file of a failed backup cannot be deleted, the execution says so and keeps the file name. The deletion of the execution deletes the file. PHP drops the name.
- A cleanup of helper containers that waits after a failed deployment does not stop another cleanup of the same server.
- The post-quantum check runs at most 30 `openssl` processes at the same time, and ends after 40 seconds. A domain that does not answer in time shows this, and the others keep their result. In PHP, the page fails.
- When a form answers with its page again, Go keeps the entry of this page active in the menu. PHP shows no active entry until the next page.
- Go answers `503` when all large requests together need more than 256 MiB: pages, webhooks, the API and the MCP server. In PHP, each request has its own limit.
- The realtime server accepts 500 connections from each public client address, or from each `/64` network with IPv6. It refuses more with `429`.
- A Sentinel report changes `updated_at` of an application only when its status changes. PHP changes it with each complete report.
- A deployment to several servers skips a server that was removed from the application after the deployment started, and writes this to its log.
- When the database refuses a value, Go shows and stores the reason without the SQL statement.
- Go keeps the SSH host key that it saw during a failed claim of a server.
- Go looks up DNS records for each request. PHP keeps the answers for 60 seconds.
- For PuTTY and XML keys, and for curves outside the Go standard library, Go shows `Error loading private key` as the public key.
- The download of a backup answers `404 Backup not found.` for a backup that does not exist and for one that the user cannot see.
- Go refuses a second start of a service from the moment that the first request arrives. PHP refuses it only when the first start has its activity.
- The MCP server refuses to stop a database or service that is stopped already, as the API and the pages do. PHP queues the stop.
- Go refuses to send an email when the settings select `starttls` and the SMTP server does not offer STARTTLS. PHP sends it without encryption.
- The pages of a database refuse a public port that another database on the server has, also while that database is stopped. PHP refuses it only when the proxy cannot open the port.
- A refused Compose file of a service is never stored, also when the service has no configuration hash yet.
- A team that requires two-factor authentication is closed for a user without it, also while the session of the user has another team open. PHP checks only the team of the session.
- An application can only be removed from a server that it uses.
- A page that refuses a user with only a project grant does not list the storages, destinations or Git sources of the team.
- A user without a verified email address can only accept an invitation with its link, which has a token. The dashboard does not list it.
- A password reset through email verifies the address of an account that an invitation created, and writes the audit event of the verification.
- The MCP server shows the address of a Git repository without its credentials, and the configuration changes hide the address.
- The checks of a Compose file read a value with a YAML tag, for example `!override`, like the value without the tag.
- Go writes an audit event for a wrong two-factor code.
- A new certificate of a database names the key of its CA (`authorityKeyIdentifier`).
- An OAuth callback with an old state does not end the sign-in that started last.
- The userinfo of an OIDC provider verifies an email address only for the same user and the same address.
- Go hides the value of a variable in logs also in the forms that shell quotes give it.
- Go refuses to deploy, restart or roll back an application without a Docker image name when it runs on several servers or uses a build server. A webhook stores the deployment as failed with the reason. PHP checks this only for some of the buttons.
- A user without write access on the whole team cannot deploy, restart or roll back an application that builds on a build server of the team.
- A user without write access on the whole team cannot make an application need a build server of the team, also when another setting causes it: the build pack, the image name, a second server, another main server, a new application or a copy.
- When a member can change an application but has no write access on the whole team, a webhook deploys it on a build server only with build settings that a finished deployment used there before. Otherwise the deployment fails with the reason in its log, until a user with write access on the whole team deploys the application. Build settings include the image name and tag, and the variables that a build reads, also those of previews. Without an earlier deployment on a build server that stored them, the webhook deployment fails also.
- For the same applications, the deployment of a user stores the configuration in `configuration_snapshot` when it is queued. When the build settings differ at the start of the build on a build server, the deployment fails, and a user with write access on the whole team must deploy again.
- `configuration_snapshot` has `preview_build_hash`, a hash of the preview variables that a build reads. A snapshot without it approves nothing.
- A build-time variable that becomes a runtime variable needs a new build.
- A deployment that falls back to the deployment server clears its reserved `build_server_id`.
- The preview of a fork stops when Coolify cannot read the Compose file for its checks.
- `Redeploy all` of a tag shows the applications that were not deployed.
- The realtime server does not start in production when `PUSHER_APP_SECRET` is empty or `coolify`. The installer and the upgrade script set a random value.
- Git uses the SSH port of a repository only for the host of the repository, and each submodule on another host uses its own port. PHP uses the port of the repository for all hosts.
- A `PATCH` of a `coolify.json` link that answers `422` for the server changes nothing. PHP keeps the new `auto_apply`.
- A deployment gives its build slot back when the build is finished, before it replaces the containers. PHP keeps the slot until the end of the deployment.
- A deployment that waited in the queue checks the Docker image name again at its start, with the message of the queue. PHP finds a missing name for a build server later.
- A clone with volume data is refused when Coolify could not start the source again without a Docker image name. PHP stops the source and leaves it stopped.
- A partial reload of a page uses the team of its record for this request only. PHP changes the team of the session, also for the other tabs.
- A user without access to the whole team can only attach tags of resources that the user can see. PHP attaches each tag of the team by its name.
- The name of a new tag cannot have spaces or more than 255 characters, also in the API. An older tag with a space can still be attached.
- The API refuses to turn on a notification channel, or to change its connection, when a required field is empty. It also clears the ntfy login that the selected method does not use. PHP checks this only on the pages.
- The API refuses to delete a variable that the Compose file uses, and to empty a required variable. The text editor for all variables also refuses an empty required variable. PHP checks the delete only on the pages.
- The import of a server refuses Docker run options of a database that the rules for an application refuse.
- The words `off`, `no` and `f` turn a setting in the `.env` of Coolify off. PHP reads them as on. Go writes a line to the log for a word that is not true or false.
- An application with a deploy key stores the SSH address of an `https://` URL, also through the API and when the repository or the key changes, and keeps the subgroups of a GitLab project. A `git://` URL is refused.
- The pages ask the Git App for the path and the ID of the repository of a new application, as the API does. PHP takes both from the form.
- The pages generate no domain for a new Docker Compose application, as the API does. Its services have their own domains.
- The page of a Swarm destination refuses to delete it while it has resources, as the API does.
- A destination that an application uses as an additional one cannot be deleted. PHP counts only the primary destination of an application.
- The deletion of a destination succeeds when its Docker network is already gone. With Docker 28 and later, PHP reports an error, because Docker prints one more line.
- `DELETE /applications/{uuid}/destinations/{destination_uuid}` cancels the deployments of the application on that destination and stops the containers on the server before it removes the destination. The page does the same. After a failed stop it answers `409` and the destination stays. When the server does not respond, the message says that the containers may still run. The containers stay when the application uses the server with another network too.
- A deployment that is cancelled through the API or the MCP server has one audit event and one update of its GitHub deployment. PHP makes both twice.
- The `Servers` page of an application refuses a second network on a server that the application already uses, as the API does.
- `PATCH /servers/{uuid}` tests a new private key and answers `422` without a change when it cannot connect. With a new address or port in the same request, it saves both and starts a validation.
- The API marks an S3 storage as usable only after a connection test: `is_usable: true`, or a change of the connection of a usable storage, starts one. After a failed test it answers `422` and saves nothing.
- A backup schedule of the API can only get S3 storages that are usable or already selected in the schedule. PHP checks this only for volumes, and there it also refuses a selected storage that is not usable now.
- The backup pages refuse a submitted S3 storage that the schedule cannot use, as the API does. PHP leaves it out and reports a successful save. With S3 turned off, the form can still be saved.
- The deletion of a backup schedule deletes the files of all its backups with one command for each server.
- The retention of a database backup on the pages cannot be negative.
- The `Config as code` page of an environment opens only for a user who can read the whole environment. Other users do not get the link or the message of the sync status.
- The form for a new application lists the Git Apps only for a user who can use the credentials of the team.
- The status and the star of a server in the page layout need access to the whole team of the server, also while the session has another team open.
- The refusal to delete a SQLite database names only the applications that the user can see. The others are `another application`.
- The import of a server checks the imported values with the rules of the forms and the API, and names each value that must change on the source instance. PHP checks fewer values, and its messages do not tell where to change the value. Stored database credentials and the install, build and start commands stay as they are.

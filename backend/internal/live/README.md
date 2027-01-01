# Live jobs

A live job is a Go port of a class in `app/Jobs` that works on real data. The image without PHP (`COOLIFY_GO_ONLY=true`) runs the Go worker and its schedule by default, and the worker also imports the jobs that wait in Horizon. Next to PHP, the Go worker is off by default and runs only the classes in `COOLIFY_GO_JOBS`; `coolify worker` itself needs `COOLIFY_GO_WORKER=true`.

## Start a job

After the commit, Go code calls `Queue.Push` with the PHP class and the arguments by PHP parameter name:

```go
d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}})
```

- Next to PHP, by default the job goes to Horizon, where `App\Queue\GoHandoff` calls `dispatch()`. PHP then applies the queue, tries, timeout and unique lock of the class. The same call starts actions, broadcast events and notifications. A notification also needs the argument `notifiable`.
- Add each class to `GoHandoff::ALLOWED`. Set `Queue` or `Delay` only when the PHP call has `->onQueue()` or `->delay()`.
- Next to PHP, a job that is named in `COOLIFY_GO_JOBS` (comma-separated, empty by default) goes to the Go worker instead. `all` selects each class, `Notifications` all notifications, and `Events` all broadcast events. A job with no Go handler goes back to PHP. Without PHP, `COOLIFY_GO_JOBS` has no effect, all classes go to Go, and a job with no handler fails.

## Add a live job

1. Write the handler in `backend/internal/jobs/<area>` and register it in `init()`. Copy every queue property of the PHP class into `live.Options`: `$tries`, `$timeout`, `backoff()`, `retryUntil()`, `$maxExceptions`, `ShouldBeUnique`, `WithoutOverlapping`, `$deleteWhenMissingModels`, `failed()`, and a delay that the class sets itself. When the arguments set the timeout or the lock time, use `Limits`. `internal/jobs/basic` has examples for SSH, HTTP and database writes.
2. Add the package to `backend/cmd/coolify/jobs.go` and the class to `GoHandoff::ALLOWED`.
3. Add cases to `tests/Support/LaravelGoLiveJobs/<area>.php` and run `scripts/test-laravel-go-live-jobs <area>`.

A queued action uses `live.RegisterAction("Database\\StartDatabase", ...)` with its class below `App\Actions`. Its arguments are the parameters of `asJob()` or `handle()`.

Rules for a handler:

- Read a model argument into a `handoff.ModelRef`. Return `live.ErrMissingModel` when the model is gone.
- Use `d.Now()`, `d.Remote`, `d.HTTP`, and `d.Write.InTx` for model writes. Do not hold a transaction open during SSH or HTTP calls.
- `live.Attempt(ctx)` is `attempts()`, `live.ID(ctx)` is the uuid of the job, `live.Release(delay)` is `release()`, and `live.Fail(err)` is `fail()`. Any other error counts as an exception.
- A handler must run every job of its class, because an installation without PHP has no Horizon.
- Stop when `ctx` ends. The worker cannot stop a handler that ignores it.
- A job can run again after a crash if it has tries left, as in PHP.

## Case files

A file returns `seed`, a closure that runs once, and `cases` by name. The test copies the seeded database for each runtime, runs one attempt, and compares the changed rows, queued jobs, SSH commands and HTTP requests.

| Key | Meaning |
| --- | --- |
| `job`, `args` | The class and its arguments. A model is `['model' => 'Server', 'id' => 0]`. |
| `outcome` | `done`, `failed`, `retried`, or `dropped` (another job holds the unique lock) |
| `seed` | Closure that seeds a database for this case alone, instead of `seed` of the file |
| `before` | Closure that changes the database or Redis before each run |
| `ssh`, `http` | Rules for the fake servers, see `Tests\Support\LaravelGoStubs\OutsideWorld` |
| `delay` | Seconds that the class delays itself, for example in `configureJob()`. The test checks the delay and then runs the job at once. |
| `cache` | Cache keys whose value and time to live must be equal |
| `env` | More variables for the Go process |
| `normalize` | Closure that replaces other random text in a result, for example new certificates |
| `check` | Closure with the PHP result. Use it to show that the case does real work. |
| `runtimes` | `['go']` for a case that PHP cannot run in the test, for example a worker timeout. `check` then gets the Go result and must prove it alone. |

The harness fails a case with the outcome `done` that changes nothing. When that is right, put its name in the `idle` list of the file. A case in this list fails when its job does something.

The harness also fails when no case of a file used a reply in `ssh` or `http`. Many cases can share a reply, so this check runs after the last case of the file. Add `'optional' => true` to a reply that no job always needs.

Set `LARAVEL_GO_DUMP` to a directory to write both results of each case as JSON, for a full `diff`.

## Run the worker

Set `COOLIFY_GO_WORKER=true`, `COOLIFY_GO_JOBS`, `DATABASE_URL`, `COOLIFY_QUEUE_URL` (Laravel's queue database), `COOLIFY_CACHE_URL` (Laravel's cache database), `REDIS_PREFIX`, `CACHE_PREFIX`, `HORIZON_PREFIX`, `APP_KEY` and `COOLIFY_ROOT`, then run `go run ./cmd/coolify worker` in `backend`. After SIGTERM, running jobs have `WORKER_GRACE` seconds to finish: 60 by default, 5 in the image, because Docker kills the container after 10 seconds. Then their contexts end. `coolify worker:terminate` in the container lets them finish without a limit, and then `coolify start` starts the worker again.

A running job holds a lease of one minute, which the worker renews. Failed jobs go to `failed_jobs`, and `queue:retry` queues them again. The log has no error texts, because they can hold secrets.

Each job waits on the queue that PHP uses for its class (`queues.json`). After you change a queue in PHP or add a class to `GoHandoff::ALLOWED`, run `LARAVEL_GO_UPDATE_METADATA=1 php artisan test --compact tests/Feature/LaravelGoQueuesTest.php`.

| Installation | Slots |
| --- | --- |
| Self-hosted | One pool with `WORKER_MAX_PROCESSES` slots, 4 by default. `high` starts before `default`. |
| Cloud | One pool for each queue: `WORKER_<QUEUE>_PROCESSES`, for each node. The defaults are 60 for `DEPLOYMENTS`, `CRONS`, `HIGH` and `MAINTENANCE`, 40 for `DEFAULT`, 10 for `WEBHOOKS` and 20 for `SENTINEL` |

An instance admin can change the slots of a pool while the worker runs: on `Settings` > `Workers`, with `POST /api/v1/workers/{host}/slots`, or with the MCP tool `manage_workers`. The worker uses the saved number (1 to 500) in a few seconds and after each restart, instead of the number of the environment. A lower number stops no running job. Self-hosted instances have one saved number for all workers, because the host is the ID of the container. On Cloud, each host has its own. The code is in `slots.go`.

`WORKER_DB_CONNECTIONS` limits the PostgreSQL connections: 16, or 64 on Cloud. An invalid number stops the worker.

These variables of Horizon have a meaning in Go. A `WORKER_*` variable wins, and an invalid number in a `HORIZON_*` variable gives the default. All other `HORIZON_*` settings of Horizon have no effect.

| Variable | In place of | Sets |
| --- | --- | --- |
| `WORKER_ENABLED` | `HORIZON_ENABLED` | Whether this node runs jobs |
| `WORKER_MAX_PROCESSES` | `HORIZON_MAX_PROCESSES` | The slots, self-hosted |
| `WORKER_<QUEUE>_PROCESSES` | `HORIZON_<QUEUE>_PROCESSES` | The slots of a queue, Cloud |
| `WORKER_TIMEOUT` | `HORIZON_TIMEOUT` | The longest database import, and when an interrupted scheduled run counts as failed |

## Run several nodes

All nodes share the queues in Redis. Each worker reports itself every second (`nodes.go`), and `Settings` > `Workers`, `GET /api/v1/workers` and the MCP tool `list_workers` show the nodes, the queues, the next 50 waiting and delayed jobs of each queue, and the schedule. The scheduler publishes its events every minute (`PublishSchedule` in `status.go`).

- The page, `POST /api/v1/workers/{host}/pause` and the MCP tool `manage_workers` pause any node, because the pause is a key in Redis.
- On Cloud, `coolify worker:drain` pauses the worker of the node and moves its work, and `worker:continue` ends the pause. See [the Cloud guide](../../../docs/cloud-horizon-workers.md).
- PHP does not read the Go queues. After an hour without a Go worker, the next one moves the older jobs to the failed jobs (`go-workers:since` in `nodes.go`).
- `scripts/test-laravel-go-nodes` proves this with real processes.

## Run the schedule

With `COOLIFY_GO_SCHEDULER=true`, the Go worker also starts the events of the schedule. `coolify worker` leaves it off by default. `coolify start` sets it from `SCHEDULER_ENABLED`, which is on by default. The code is in `internal/scheduler`.

- PHP and Go use the same `onOneServer` and `withoutOverlapping` locks, so an event starts once for each minute, also while both run.
- A scheduled job goes to Horizon next to PHP, or to Go when `COOLIFY_GO_JOBS` has its name. Without PHP, all scheduled jobs go to Go. The due backups, tasks and Docker cleanups start in the scheduler itself, as with `scheduled:dispatch`.
- The Artisan commands of the schedule run in the scheduler too (`internal/cleanup`, `internal/projectconfig`, `internal/dns` and `internal/instanceupdate`). PHP keeps only `horizon:snapshot`, because the metrics belong to Horizon.
- To change an event, change `Kernel.php` and `internal/scheduler/events.go`, then run `scripts/test-laravel-go-live-jobs scheduler`.

# Coolify Cloud Horizon worker pools

Coolify Cloud runs Horizon on two app nodes that share one Redis. On Cloud
(`SELF_HOSTED=false`, `APP_ENV=production`), `config/horizon.php` provisions
one fixed-size supervisor per queue. A busy queue cannot starve the others.

| Supervisor    | Queue         | Env variable                    | Default per node |
|---------------|---------------|---------------------------------|------------------|
| `deployments` | `deployments` | `HORIZON_DEPLOYMENTS_PROCESSES` | 60               |
| `crons`       | `crons`       | `HORIZON_CRONS_PROCESSES`       | 60               |
| `high`        | `high`        | `HORIZON_HIGH_PROCESSES`        | 60               |
| `default`     | `default`     | `HORIZON_DEFAULT_PROCESSES`     | 40               |
| `maintenance` | `maintenance` | `HORIZON_MAINTENANCE_PROCESSES` | 60               |
| `webhooks`    | `webhooks`    | `HORIZON_WEBHOOKS_PROCESSES`    | 10               |
| `sentinel`    | `sentinel`    | `HORIZON_SENTINEL_PROCESSES`    | 20               |

- Counts apply to **each node**. Two nodes with the defaults run 620 workers.
- `maintenance` runs Docker cleanups (scheduled, manual, and the cleanup
  that runs after a resource stops) and the weekly server patch checks.
  Remote prunes and package checks can be slow, so this pool limits how many
  of them run at the same time and keeps them away from the `high` workers. It is added on top of the other
  pools. Each cleanup has a 600 s timeout, and only one cleanup runs per
  server at a time. Self-hosted instances keep cleanups on `high`.
- `webhooks` processes GitHub pull request webhooks, Stripe events, and the
  server limit checks that follow subscription changes, so a full `high`
  queue cannot delay them. These jobs are short (60 s timeout or
  less). Self-hosted instances keep them on `high`.
- `sentinel` processes Sentinel pushes (`PushServerUpdateJob`), so a burst
  of pushes from many servers cannot take the workers of the other pools.
  Self-hosted instances keep them on the default queue.
- Each pool has `minProcesses = maxProcesses` and `balance = false`. Horizon
  does not scale them.
- A value that is not a positive integer falls back to the default.
- `HORIZON_QUEUES`, `HORIZON_MIN_PROCESSES`, `HORIZON_MAX_PROCESSES`, and the
  `HORIZON_BALANCE*` variables have no effect on Cloud production. They still
  configure the self-hosted `s6` supervisor and the `local` environment.
- Timeout, retry, memory, and recycling settings (`HORIZON_TIMEOUT`,
  `HORIZON_MAX_TIME`, `maxJobs`, `memory`, `tries`) are the same as for
  self-hosted.
- The config reads `SELF_HOSTED` with `env()` and does not call `isCloud()`,
  because `isCloud()` reads the config repository, which is not complete while
  config files load.

## Sample Cloud configuration

Put these values in the `.env` of each node. The values are the defaults, so
set only the values that you change.

```dotenv
SELF_HOSTED=false
APP_ENV=production
HORIZON_DEPLOYMENTS_PROCESSES=60
HORIZON_CRONS_PROCESSES=60
HORIZON_HIGH_PROCESSES=60
HORIZON_DEFAULT_PROCESSES=40
HORIZON_MAINTENANCE_PROCESSES=60
HORIZON_WEBHOOKS_PROCESSES=10
HORIZON_SENTINEL_PROCESSES=20
# Worker timeout. Must stay above the longest job timeout (36000 s) and below
# retry_after (86400 s). The config clamps it to 36600..85800.
HORIZON_TIMEOUT=36600
```

Redis that holds queues must use `maxmemory-policy noeviction`. An evicting
policy deletes queued jobs without an error.

## Worker shutdown, retry_after, and interrupted jobs

- **Graceful (`php artisan horizon:terminate`)**: workers stop taking new
  jobs and finish the current job. `fast_termination` is `false`, so the
  master waits until the last worker exits. This can take up to the longest
  job timeout. Waiting jobs stay in Redis. The other node continues to
  process them.
- **Forced (SIGKILL, container stop after its grace period, OOM kill)**: the
  running job stays in `queues:<queue>:reserved`. Redis gives it to a worker
  again only after `retry_after` (86400 s). Then the job has attempt 2:
  - Jobs with `tries = 1` fail with `MaxAttemptsExceededException` and their
    `failed()` method runs.
  - A `ScheduledTaskJob` does not run its command again. It fails.
  - A scheduled occurrence that a killed worker claimed is marked `failed`
    ("interrupted") when it is older than the worker timeout plus 15 minutes.
    It is not run again, because part of its remote work can be done.
- Do not lower `retry_after` below the worker timeout. A running job would
  then be given to a second worker.

### The Go worker (mixed image)

The mixed image can run the Go worker next to Horizon. It has its own commands
and its own time limit:

- **Graceful**: run this command in the container of the node:

  ```bash
  docker exec coolify coolify-go-worker -terminate
  ```

  The worker takes no new job, waits for its running jobs without a time
  limit, and exits. s6 then starts it again. The command returns at once and
  needs no settings. The report of the node shows the state `stopping` during
  the wait. While the worker waits, new Go jobs of this node run only on the
  Go worker of another node. The restart also ends a pause.
- The new worker reads the Laravel configuration again, so run `config:cache`
  first when you use it. The `COOLIFY_GO_*` variables come from the
  environment of the container. Docker Compose sets it when it creates the
  container, so a change of them needs a new container.
- **SIGTERM (`docker stop`, an upgrade, a new container)**: the running jobs
  have `COOLIFY_GO_WORKER_GRACE` seconds, 5 by default. Then the worker stops
  them and stores their results. A deployment with one try fails then. A
  second SIGTERM changes nothing. A SIGTERM during the graceful wait starts
  this limit.
- Docker kills the container 10 seconds after `docker stop`, because the
  Compose files and `upgrade.sh` set no other limit. s6 adds no limit of its
  own. A killed job is not lost: its lease ends after one minute, and another
  Go worker takes it. A job without another try is then recorded as failed
  once, and does not run again.

To let long jobs finish when the container stops, set both limits. Keep the
grace at least one minute shorter than the limit of Docker, because a stopped
deployment still cleans up on the server. `docker stop` and `upgrade.sh` use
the limit that the container got when it was created.

```yaml
# /data/coolify/source/docker-compose.custom.yml
services:
  coolify:
    stop_grace_period: 1h
    environment:
      - COOLIFY_GO_WORKER_GRACE=3500
```

### Which settings need new workers

| Change                                                    | Needed action                                    |
|-----------------------------------------------------------|--------------------------------------------------|
| `HORIZON_*_PROCESSES`, `HORIZON_TIMEOUT`, queue names      | `config:cache` and `horizon:terminate`           |
| Horizon `trim` values                                     | `config:cache` and `horizon:terminate`           |
| `retry_after` (`config/queue.php`)                        | `config:cache` and `horizon:terminate`           |
| Application code (jobs, queues, middleware)               | New image, then `horizon:terminate`              |
| New database migration                                    | `php artisan migrate` before new workers start   |

## Drain a node

Use `horizon:drain` before you stop or restart one node and do not want to
wait for its long deployments and backups. Run it on the node to drain. The
other node must run Horizon and must not be paused. The command refuses to
run if it is not. See [Drain a node with the Go worker](#drain-a-node-with-the-go-worker)
for the mixed image.

```bash
docker exec coolify php artisan horizon:drain --dry-run
docker exec coolify php artisan horizon:drain --timeout=120
```

- `--dry-run` lists the running work of this node. It does not pause Horizon
  and changes nothing.
- The command pauses Horizon on this node. Workers finish the current job
  and take no new job. Workers are not killed, because Horizon starts a
  killed worker again unpaused.
- Deployments: the command cancels the old deployment and removes its
  helper container. Then it queues a new deployment with the same settings
  (commit, pull request, server, build server, restart, rollback, image tag).
  The new deployment obeys the concurrent build limit of the server. The log
  of the old deployment shows the UUID of the new deployment. If a deployment
  of the same commit is already queued, the command does not queue a copy.
- Scheduled tasks, database backups, and storage backups: the command stops
  the SSH commands of the job and removes the backup helper containers on
  the server. A stopped storage backup starts the containers that it stopped
  again. The execution shows "Stopped: moved to another worker node." The
  team gets no failure notification for it.
- After the old job has ended, the command queues the same task or backup
  again. The other node runs it. If the old job still runs after
  `--timeout` seconds, the command does not queue it again and shows it in
  the result. Run the command again to retry.
- The node stays paused until you run `php artisan horizon:continue` or
  restart Horizon.

A stopped scheduled task command can still finish inside the container on
the server. The new run can then do the same work a second time. A stopped
database dump can also finish on the server, but its file is not used.

### Drain a node with the Go worker

The same command drains Horizon and the Go worker of the node. Without a Go
worker on the node, nothing in this section applies.

1. Look at the running work, and then drain:

   ```bash
   docker exec coolify php artisan horizon:drain --dry-run
   docker exec coolify php artisan horizon:drain --timeout=120
   ```

   The command pauses both and waits until both report `paused`, which takes
   up to 60 seconds. Then it moves the work of both. In the Go worker it stops
   only the SSH commands of scheduled tasks and backups. Its other jobs
   finish.
2. Restart or replace the node. Other jobs of the node can still run. Look at
   the running jobs of the node first if you want to wait for them.
3. If the node did not restart, end both pauses with one command:

   ```bash
   docker exec coolify php artisan horizon:continue
   ```

   A restart of Horizon or of the Go worker ends only its own pause. The pause
   of the Go worker also ends after 7 days.

Which node can take the work:

- Another node must run Horizon and must not be paused, also when it runs the
  Go worker. `COOLIFY_GO_JOBS` selects only jobs that Go code starts. The
  drain runs in PHP, so the new deployments, tasks, and backups always go to
  Horizon.
- If other nodes run the Go worker, at least one of them must not be paused or
  stopping. It takes the jobs that wait in the Go queues.
- If no other node runs the Go worker, the command continues with a warning.
  A node with the mixed image and without `COOLIFY_GO_JOBS` and
  `COOLIFY_GO_SCHEDULER` gives the waiting Go jobs to Horizon. If there is no
  such node, they wait in Redis until the Go worker continues.

## Rollout

Do these steps on one node at a time. Do not flush Redis or clear queues.

1. Run the database migrations once (the new volume backup recovery columns
   must exist before the new scheduler runs):

   ```bash
   docker exec coolify php artisan migrate --force
   ```

2. Optional: set the `HORIZON_*_PROCESSES` variables in the node's `.env`.
   Remove manual pool overrides from earlier hotfixes.
3. Rebuild the configuration cache:

   ```bash
   docker exec coolify php artisan config:cache
   ```

4. Restart Horizon on this node only. `horizon:terminate` lets the running
   jobs finish, then s6 starts Horizon again with the new configuration:

   ```bash
   docker exec coolify php artisan horizon:terminate
   ```

   If the node runs the Go worker, restart it too:

   ```bash
   docker exec coolify coolify-go-worker -terminate
   ```

5. Make sure the seven supervisors are running on this node:

   ```bash
   docker exec coolify php artisan horizon:supervisors
   ```

6. Make sure the `maintenance`, `webhooks`, and `sentinel` queues drain (their depth goes down) and that
   `php artisan scheduled:diagnostics` shows no growing count of stale
   occurrences.
7. Do the same steps on the next node.

Jobs that the old code put on `high` (for example Docker cleanups and webhook
jobs) stay on `high`, and the `high` pool still processes them.

## Rollback

1. Deploy the previous image, or remove the `HORIZON_*_PROCESSES` overrides.
2. Run `config:cache` and `horizon:terminate` on one node at a time.
3. Jobs that wait on the `maintenance`, `webhooks`, or `sentinel` queue are not lost, but
   the old configuration has no pool for them. Keep one node with the new
   configuration until these queues are empty, or start a temporary worker:
   `php artisan queue:work redis --queue=maintenance,webhooks,sentinel --tries=1 --timeout=600`.
4. Do not roll back the migration. The old code ignores the new columns.

## Metrics to collect before you change worker counts

The incident samples are short and show only completed jobs. Collect these
values before you change pool sizes:

- Arrival and completion rate per queue (per minute).
- Age of the oldest waiting job per queue (`LINDEX queues:<queue> -1`, then
  read `pushedAt` from the payload). Do not scan the full list.
- Queue depth (`LLEN queues:<queue>`) and reserved age
  (`ZRANGE queues:<queue>:reserved 0 0 WITHSCORES`).
- Active worker processes per supervisor (count processes, not the
  Horizon reserved count; reserved entries stay after forced restarts).
- Job duration distribution (p50/p95/max) and failure/retry rate per job
  class.
- Stale scheduled occurrences per status (`scheduled:diagnostics` and the
  `open_occurrences_over_15_minutes` value in `scheduled.log`).
- Redis `used_memory` / `maxmemory`, the delta of `evicted_keys` (`INFO
  stats`), and the delta of `errorstat_OOM` (`INFO errorstats`).
- Horizon metadata size: the count of `horizon:*` job hashes and the
  `horizon:recent_jobs` / `horizon:completed_jobs` sizes.

Label metrics only by queue and job class. Do not label by resource ID or
occurrence UUID.

---
type: maintenance
---
Added the `Workers` page to the instance settings of the image without PHP, which shows the Go workers, and one tab each for the running, queued, delayed, and failed jobs, the schedule, and the queues

- The published image has no such page, API or MCP tools, because Horizon runs its jobs
- Instance admins also get the data from `GET /api/v1/workers` and the MCP tool `list_workers`
- The page also lists the newest failed jobs, 10 on each page. A click on a job shows its full error, and instance admins can retry or delete it. The API has the same under `/api/v1/workers/failed-jobs`, and MCP has the tool `manage_failed_jobs`
- `Delayed` lists the jobs that start later, and `Schedule` lists the recurring events of the Go scheduler with their next run
- `Pause` stops a worker from taking new jobs, for example before a restart of its node. The page shows `Safe to restart` when the paused worker has no running jobs, and `Continue` ends the pause. The API has the same under `/api/v1/workers/{host}`, and MCP has the tool `manage_workers`
- `Change slots` sets how many jobs a pool of a worker runs at the same time, without a restart. The number stays after a restart, and `WORKER_MAX_PROCESSES` is the default. The API has the same under `/api/v1/workers/{host}/slots`, and MCP in `manage_workers`

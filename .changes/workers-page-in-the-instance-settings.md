---
type: added
---
`Workers` page in the instance settings, which shows the experimental Go workers, and one tab each for the running, queued, delayed, and failed jobs, the schedule, and the queues

- It matters only for instances that run the Go services. Without a Go worker, Horizon runs all jobs
- Instance admins also get the data from `GET /api/v1/workers` and the MCP tool `list_workers`
- The page also lists the newest failed jobs, 10 on each page. A click on a job shows its full error, and instance admins can retry or delete it. The API has the same under `/api/v1/workers/failed-jobs`, and MCP has the tool `manage_failed_jobs`
- `Delayed` lists the jobs that start later, and `Schedule` lists the recurring events of the Go scheduler with their next run
- `Pause` stops a worker from taking new jobs, for example before a restart of its node. The page shows `Safe to restart` when the paused worker has no running jobs, and `Continue` ends the pause. The API has the same under `/api/v1/workers/{host}`, and MCP has the tool `manage_workers`

---
type: added
---
`Workers` page in the instance settings, which shows the experimental Go workers, their running jobs, and their queues

- It matters only for instances that run the Go services. Without a Go worker, Horizon runs all jobs
- Instance admins also get the data from `GET /api/v1/workers` and the MCP tool `list_workers`

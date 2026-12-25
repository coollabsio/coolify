# Synthetic job worker

This is the first prototype of the jobs in Go. It is not part of the image, and it never runs a job of an installation. The real worker is [`cmd/worker`](../../internal/live/README.md), which has 92 of the 95 PHP jobs.

The prototype runs 16 jobs on made-up rows in its own schema of a test database, with recorded replies. It shows how a queue in PostgreSQL behaves when a worker stops, when two workers want one job, and when a job is tried again. It reads no Laravel queue.

## Run the tests

`scripts/test-laravel-go` runs them with all other Go tests. To run only these, start a disposable PostgreSQL 15 on `127.0.0.1` with the database `coolify_testing`, set `TEST_DATABASE_URL`, and run:

```bash
cd backend
go test -race -count=1 ./cmd/jobs ./internal/job...
```

`TestLiveJobCoverage` in `cmd/worker` counts the jobs of the real worker. `TestJobRegistryCoverage` counts this prototype together with a part of them.

## Commands

Set `LARAVEL_GO_TEST_SCHEMA` to `job_pilot_` and 16 lowercase hexadecimal characters.

| Command | Work |
| --- | --- |
| `go run ./cmd/jobs init` | Creates the schema with the queue and the fixture tables |
| `go run ./cmd/jobs enqueue < job.json` | Adds one job: `kind`, `key`, `payload` and `available_at`, and optionally `max_attempts` (1 to 5) and `backoff_seconds`. The same `kind` and `key` returns the existing job. |
| `go run ./cmd/jobs work 2026-01-01T00:00:00Z` | Runs at most one job that is due at this time. It prints the state, for example `idle`, `retry` or `failed`. |

A job and its changes are committed together. A worker that stops before the commit leaves the job in the queue without changes.

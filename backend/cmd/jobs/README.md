# Synthetic Go job worker

Use this worker to compare job behavior with PHP fixtures. It uses PostgreSQL 15 in an isolated test schema. It does not read Laravel queue payloads or consume Redis or Horizon queues. PHP remains the production owner. The Go handlers use synthetic rows, recorded replies and captured effects. A successful job does not prove that a live provider or remote server accepted a request.

## Run the tests

From the repository root, `scripts/test-laravel-go` starts disposable PostgreSQL and Redis containers and runs the Go race tests. The following command lists the registered job count and every remaining PHP class without a database.

```bash
cd backend
go test -count=1 -v -run '^TestJobRegistryCoverage$' ./cmd/jobs
```

With a disposable fixture database, run `go test -race -count=1 ./cmd/jobs ./internal/job...` from `backend/`. Set `TEST_DATABASE_URL` to that PostgreSQL connection URL. The worker accepts only the host `127.0.0.1`, database `coolify_testing`, and a single connection target. Do not copy production data or keys into this environment.

## Exercise a deployment plan

Use a fresh disposable database and keep the same shell for this example. Run the commands from `backend/`. Supply `TEST_DATABASE_URL` in the environment. Configure `psql` with its standard PostgreSQL environment variables for the same database. Keep credentials out of command arguments.

```bash
export LARAVEL_GO_TEST_SCHEMA="job_pilot_$(openssl rand -hex 8)"
go run ./cmd/jobs init
psql -X -v ON_ERROR_STOP=1 -v schema="$LARAVEL_GO_TEST_SCHEMA" <<'SQL'
SET search_path TO :"schema";
INSERT INTO jobplans_requests(team_id, operation, fixture, resource_uuid)
VALUES (0, 'application.deploy', 'dockerimage', 'goldenimage0000000000001')
RETURNING id;
SQL
go run ./cmd/jobs enqueue <<'JSON'
{"kind":"ApplicationDeploymentJob","key":"demo","payload":{"request_id":1,"team_id":0},"available_at":"2026-01-01T00:00:00Z"}
JSON
go run ./cmd/jobs work 2026-01-01T00:00:00Z
psql -X -v ON_ERROR_STOP=1 -v schema="$LARAVEL_GO_TEST_SCHEMA" <<'SQL'
SELECT status, job_id, call_count, file_count FROM :"schema".jobplans_requests;
SQL
```

The example assumes request ID 1 in an empty schema. The expected state is `finished` with a job ID and recorded calls and files. Repeat the work command to see `idle`. Remove the disposable database when finished.

## Delivery and recovery

- `init` creates the private schema, queue and fixture tables. It does not seed jobs. The schema name must start with `job_pilot_` and end with 16 lowercase hexadecimal characters.
- `enqueue` reads one JSON object from standard input. Use the PHP job class basename as `kind`. Select a unique `key` for each logical job, including the team and occurrence when relevant. Reusing the same kind and key returns the existing state. A different payload or retry policy causes an error. Repeating a request does not change the due time.
- `work` takes one RFC3339 timestamp and handles at most one due job. Run a second process for concurrent work. The queue uses [row locks with SKIP LOCKED](https://www.postgresql.org/docs/15/sql-select.html#SQL-FOR-UPDATE-SHARE). A successful attempt commits the handler's database changes and acknowledgement together. Interruption before commit releases the claim and rolls back its changes.
- A handler error rolls back its changes using a [pgx savepoint](https://pkg.go.dev/github.com/jackc/pgx/v5#Tx). By default, one failure ends the job. Set `max_attempts` from 1 to 5 and `backoff_seconds` from 1 to 86400 for other policies. The default backoff is 60 seconds. A retry becomes eligible relative to the supplied worker time. The worker emits `retry` or `failed` and exits with a nonzero status on terminal failure.
- If the client loses the acknowledgement, enqueue the same logical job again to read the stored state. Do not use a new key. Check the handler's fixture tables for business outcomes, including cancellation or rejected operations. A completed queue entry means the handler recorded the outcome.

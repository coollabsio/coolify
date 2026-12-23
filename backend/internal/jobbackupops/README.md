# Backup job replay

Use the isolated Go queue with a disposable `coolify_testing` database.
The worker reads synthetic snapshots from `jobbackupops_schedules` in its
private schema. Leave PHP in charge of production jobs.

Each schedule has a `kind` of `database` or `volume`, a positive `id`, a
`team_id` and a JSON `fixture`. Supply one archive per selected database
or exactly one per volume. The following volume fixture records a partial
upload to two destinations. The second destination also rejects cleanup.

```json
{
  "enabled": true,
  "save_s3": true,
  "disable_local_backup": true,
  "archives": [{
    "size": 12,
    "replicas": [{"storage_id": 7, "uploaded": true}, {"storage_id": 8}]
  }],
  "cleanup_errors": {"8": "NoSuchBucket"}
}
```

| Job | Example queue payload |
| --- | --- |
| DatabaseBackupJob | `{"team_id":0,"backup_id":9}` |
| VolumeBackupJob | `{"team_id":0,"backup_id":9,"occurrence_uuid":"one"}` |
| VolumeBackupRecoveryJob | `{"team_id":0,"backup_id":9,"execution_id":1}` |

Omit `occurrence_uuid` to simulate a manual backup. Scheduled jobs skip
disabled schedules and claim each occurrence once per team and schedule.
Inspect `jobbackupops_runs.outcome` for status, event labels and execution
IDs. The schedule snapshot holds updated executions and pending recovery.
In the example, the local copy and replica 7 survive. Recovery records
`s3_bucket` and suppresses further automatic attempts until intervention.

The fixture supplies database selection, archive size in bytes, elapsed
seconds since the run began, exit codes and storage results. For streaming,
set `streamable` on a single destination. If the client fails,
`archive_complete` and `observed_sizes` let the worker check the recorded
provider responses. Set `multipart_in_progress` for the longer retry window.
The worker does not run remote commands, transfer files, access storage,
deliver notifications or schedule a recovery job. Enqueue recovery explicitly.

Run `cd backend && go test -race -v ./internal/jobbackupops`. The queue
integration test requires `TEST_DATABASE_URL` for disposable loopback PostgreSQL.

# Synthetic cleanup jobs

These job handlers update a JSON snapshot in a private `job_pilot_` schema of the loopback `coolify_testing` PostgreSQL database. The worker locks the snapshot in the same transaction that records job completion. A failed attempt leaves the snapshot unchanged.

Run `scripts/test-laravel-go` from the repository root to exercise the PostgreSQL transaction, rollback and isolation tests. Run `cd backend && go test ./internal/jobcleanup` for the decision tests alone. Install PHP dependencies with Composer to also compare retention decisions with the PHP helper.

The [fixture](testdata/cleanup.json) contains synthetic metadata and uses 2026-02-04 at 12:00 UTC as its evaluation time. Load it as the `state` column of row 1 in `jobcleanup_fixtures` in the worker's private schema. Each job requires a positive fixture ID and an explicit time. For example, enqueue the following payload with the jobs command.

```json
{
  "kind": "CleanupInstanceStuffsJob",
  "key": "instance-1-202602041200",
  "available_at": "2026-02-04T12:00:00Z",
  "payload": {"fixture": 1, "now": "2026-02-04T12:00:00Z"}
}
```

| Job | Additional payload fields | Effect in the snapshot |
| --- | --- | --- |
| CleanupInstanceStuffsJob | None | Removes expired invitations and unused invitee accounts. Clears expired email changes. Applies backup retention and throttle cleanup intervals. Fails stopped deployments and records follow-up work. |
| CleanupLivewireTemporaryUploads | None | Removes uploads older than one hour under the temporary upload directory. |
| CleanupUnusedSshKeys | None | Removes old unused file entries. Preserves locks, referenced keys and both sides of active rotations. |
| DeleteFileDownloadJob | `s3_storage_id` and `key` | Removes the matching download from its storage. |
| CleanupHelperContainersJob | `server_id` | Removes finished helper and abandoned transfer containers on that server. |
| CleanupOrphanedPreviewContainersJob | None | Resolves preview owners on eligible servers and removes previews with missing pull requests. |

The snapshot supplies the results of membership, account, storage, lock, owner and deployment lookups. Keep soft-deleted subjects and previews in the fixture. The tests simulate successful storage operations unless a failure is specified. The jobs do not connect to servers, read key material, access disks or buckets, or dispatch follow-up requests to PHP.

package horizon

import (
	"path/filepath"
	"testing"

	"app/internal/database"
)

func TestOlderFailedJobSummariesHideSecrets(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "jobs.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE failed_jobs (id integer primary key, uuid text, queue text, payload text, exception text, failed_at timestamp)"); err != nil {
		t.Fatal(err)
	}
	const cause = "failed: -----BEGIN PRIVATE KEY-----\nsample\n-----END PRIVATE KEY-----\ntrace"
	if _, err := db.Exec("INSERT INTO failed_jobs (uuid,queue,payload,exception,failed_at) VALUES ('old','high','{}',$1,'2026-01-01 00:00:00')", cause); err != nil {
		t.Fatal(err)
	}
	list, err := FailedJobs(t.Context(), db, FailedLimit)
	if err != nil {
		t.Fatal(err)
	}
	job, err := FindFailed(t.Context(), db, "old")
	if err != nil {
		t.Fatal(err)
	}
	const want = "failed: <REDACTED>"
	if len(list) != 1 || list[0].Error != want || job.Error != want || job.Exception == nil || *job.Exception != cause {
		t.Errorf("list = %+v, detail = %+v", list, job)
	}
}

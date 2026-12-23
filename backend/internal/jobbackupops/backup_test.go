package jobbackupops

import (
	"slices"
	"testing"
	"time"

	"app/internal/jobcleanup"
)

var tick = time.Date(2026, 1, 7, 5, 0, 0, 0, time.UTC)

func TestRecoveryDrainsEachStepAndKeepsFirstFailure(t *testing.T) {
	f := fixture{RestartExit: 255, CleanupErrors: map[int64]string{8: "AccessDenied"}, Pending: map[int64]recovery{9: {Restart: true, Partial: []int64{7, 8, 11}}}}
	f.Executions = []jobcleanup.Execution{{ID: 9, Filename: "fixture", Copies: []int64{11}}}
	got := f.recover(9, tick)
	pending := f.Pending[9]
	if got.Status != "server_unreachable" || pending.Attention || !pending.Restart || !slices.Equal(pending.Partial, []int64{8}) || pending.Last == nil || !pending.Last.Equal(tick) {
		t.Fatalf("first attempt: %+v %+v", got, pending)
	}
	f.RestartExit = 0
	got = f.recover(9, tick.Add(time.Hour))
	if got.Status != "s3_auth" || !slices.Equal(got.Events, []string{"RecoveryFailed"}) || f.Pending[9].Restart || !f.Pending[9].Attention {
		t.Fatalf("second attempt: %+v", got)
	}
	delete(f.CleanupErrors, 8)
	if f.recover(9, tick).Status != "ignored" {
		t.Fatal("manual attention must stop automatic retries")
	}
	pending = f.Pending[9]
	pending.Attention = false
	f.Pending[9] = pending
	if f.recover(9, tick).Status != "recovered" || len(f.Pending) > 0 || !slices.Equal(f.Executions[0].Copies, []int64{11}) {
		t.Fatal("did not preserve successful copy")
	}
}

func TestDatabaseBatch(t *testing.T) {
	f := fixture{Timeout: 60, Archives: []archive{{Database: "sales", Bytes: 150, Replicas: []replica{{Store: 1, Uploaded: true}, {Store: 2}}}, {Database: "users", Bytes: 35, Elapsed: 60}, {Database: "other", Bytes: 0}}}
	f.SaveS3 = true
	f.DisableLocal = true
	f.Executions = []jobcleanup.Execution{{ID: 1, Status: "running", Created: tick.Add(-121 * time.Second)}, {ID: 2, Status: "running", Created: tick.Add(-120 * time.Second)}}
	out, err := f.backup(false, tick)
	if err != nil || len(f.Executions) != 5 || !slices.Equal(out.Events, []string{"BackupSuccessWithS3Warning", "BackupFailed", "BackupFailed"}) {
		t.Fatalf("batch %+v %v", out, err)
	}
	if f.Executions[0].Status != "failed" || f.Executions[1].Status != "running" || f.Executions[2].LocalDeleted || !slices.Equal(f.Executions[2].Copies, []int64{1}) || f.Executions[3].Status != "failed" || f.Executions[4].Status != "failed" {
		t.Fatalf("unexpected executions: %+v", f.Executions)
	}
}

func TestVolumeRetentionAndStreaming(t *testing.T) {
	f := fixture{Incident: true, Archives: []archive{{Bytes: 1 << 30, Exit: 1, Replicas: []replica{{Store: 20, Uploaded: true, Streamable: true}}}}}
	f.DisableLocal = true
	f.SaveS3 = true
	f.S3 = jobcleanup.Retention{Amount: 1}
	f.Local = jobcleanup.Retention{Days: 2}
	f.Executions = []jobcleanup.Execution{
		{ID: 1, Created: tick.AddDate(0, 0, -3), Status: "success", Copies: []int64{10, 20}},
		{ID: 2, Created: tick.AddDate(0, 0, -2), Status: "success", Copies: []int64{20}},
		{ID: 3, Created: tick.AddDate(0, 0, -7), Status: "failed", LocalDeleted: true},
	}
	f.Pending = map[int64]recovery{3: {Restart: true}}
	out, err := f.backup(true, tick)
	if err != nil || !slices.Equal(out.Events, []string{"BackupSuccess", "ScheduledJobRecovered"}) || len(f.Executions) != 4 || !f.Executions[0].LocalDeleted || !slices.Equal(f.Executions[0].Copies, []int64{10}) || f.Executions[1].LocalDeleted || len(f.Executions[1].Copies) != 0 || !f.Executions[3].LocalDeleted {
		t.Fatalf("retention: %+v %+v %v", out, f.Executions, err)
	}
}

func TestVolumeDefaultTimeout(t *testing.T) {
	f := fixture{Archives: []archive{{Bytes: 450, Elapsed: 3601}}}
	out, err := f.backup(true, tick)
	if err != nil || out.Status != "completed" {
		t.Fatal("volume must allow backups lasting over an hour")
	}
}

func TestDatabaseSkipReasons(t *testing.T) {
	f := fixture{Stopped: true, Archives: []archive{{Bytes: 30}}}
	out, err := f.backup(false, tick)
	if err != nil || out.Status != "database_not_running" || len(f.Executions) != 0 {
		t.Fatal("stopped resources must not create partial files")
	}
	f.Instance = true
	f.Busy = true
	f.Deploying = true
	out, err = f.backup(false, tick)
	if err != nil || out.Status != "application_deployment_in_progress" || len(f.Executions) != 1 || f.Executions[0].Status != "failed" || len(out.Events) != 0 {
		t.Fatal("deployment takes precedence and records a silent skip")
	}
	f.Deploying = false
	out, err = f.backup(false, tick)
	if err != nil || out.Status != "database_operation_in_progress" || len(f.Executions) != 2 || len(out.Events) != 0 {
		t.Fatal("backup must skip an active import")
	}
	f.Busy = false
	out, err = f.backup(false, tick)
	if err != nil || out.Status != "completed" || f.Executions[2].Status != "success" {
		t.Fatal("instance database bypasses the stopped check")
	}
}

func TestVolumeSizeBudget(t *testing.T) {
	f := fixture{Archives: []archive{{Bytes: 2 << 30}}}
	f.Local = jobcleanup.Retention{MaxGB: 1}
	f.Executions = []jobcleanup.Execution{{ID: 1, Created: tick.Add(-time.Hour), Status: "success", Size: 1}}
	_, err := f.backup(true, tick)
	if err != nil || len(f.Executions) != 1 || f.Executions[0].ID != 2 {
		t.Fatal("oversized newest archive must survive")
	}
}

func TestStreamConfirmationAfterClientFailure(t *testing.T) {
	for _, test := range []struct {
		complete, multipart bool
		sizes               []int64
		want                string
	}{
		{true, false, []int64{0, 7, 10}, "success"},
		{true, false, []int64{0, 7, 8, 10}, "failed"},
		{true, true, []int64{0, 7, 8, 10}, "success"},
		{false, true, []int64{10}, "failed"},
		{true, true, []int64{9}, "failed"},
	} {
		a := archive{Exit: 2, Bytes: 10, Complete: test.complete, Multipart: test.multipart, ObjectSizes: test.sizes, Replicas: []replica{{Store: 7, Streamable: true}}}
		f := fixture{Archives: []archive{a}, CleanupErrors: map[int64]string{7: "AccessDenied"}}
		f.SaveS3, f.DisableLocal = true, true
		_, err := f.backup(true, tick)
		if err != nil || len(f.Executions) != 1 {
			t.Fatal("missing execution", err)
		}
		e := f.Executions[0]
		if e.Status != test.want || !e.LocalDeleted || slices.Contains(e.Copies, int64(7)) != (test.want == "success") || len(f.Pending[e.ID].Partial) > 0 != (test.want == "failed") {
			t.Fatalf("probes %+v got %+v pending %+v", test, e, f.Pending)
		}
	}
}

func TestUndeterminedDatabaseRecordsFailure(t *testing.T) {
	f := fixture{Undetermined: true}
	out, err := f.backup(false, tick)
	if err != nil || out.Status != "no_databases_determined" || !slices.Equal(out.Events, []string{"BackupFailed"}) || len(f.Executions) != 1 || f.Executions[0].Status != "failed" || !f.Incident {
		t.Fatal("missing database discovery failure", out, err)
	}
	f.Undetermined = false
	out, err = f.backup(false, tick)
	if err != nil || out.Status != "no_databases_selected" || len(out.Events) != 0 || len(f.Executions) != 1 {
		t.Fatal("explicit empty selection must skip silently", out, err)
	}
}

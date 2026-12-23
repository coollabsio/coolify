package jobcleanup

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 2, 4, 12, 0, 0, 0, time.UTC)

func snapshot(t *testing.T) State {
	t.Helper()
	var s State
	data, err := os.ReadFile("testdata/cleanup.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCleanupInstance(t *testing.T) {
	s := snapshot(t)
	if err := cleanupInstance(&s, request{Now: now}); err != nil {
		t.Fatal(err)
	}
	if len(s.Invitations) != 1 || s.Invitations[0].Email != "pending@example.test" || len(s.Users) != 3 || s.Users[0].Email != "pending@example.test" || s.Users[1].Email != "shared@example.test" || s.Users[2].Email != "verified@example.test" {
		t.Fatal("only expired invitations and unused invitee accounts should be removed")
	}
	if s.Users[1].Expires != nil || s.Users[1].EmailChangeCode != nil || s.Users[1].PendingEmail != nil || s.Users[2].Expires == nil || s.Users[2].PendingEmail == nil {
		t.Fatal("incorrect email expiration boundary")
	}
	if len(s.Throttles) != 1 || s.Throttles[0].ID != 2 {
		t.Fatal("wrong throttles removed")
	}
	d := s.Deployments[0]
	if d.Status != "failed" || d.FinishedAt == nil || !d.FinishedAt.Equal(now) || !d.Notify || !d.SyncGithub || !d.QueueNext || !slices.Equal(d.CleanupServers, []int64{8, 9}) || len(d.Log) != 3 {
		t.Fatal("stopped worker recovery", d)
	}
	for _, active := range s.Deployments[1:4] {
		if active.Status != "in_progress" {
			t.Fatal("failed a live or unreserved deployment", active.UUID)
		}
	}
	child := s.Deployments[4]
	if child.Status != "failed" || child.Notify || child.SyncGithub || !child.QueueNext || !slices.Equal(child.CleanupServers, []int64{8}) {
		t.Fatal("incorrect child deployment recovery", child)
	}
	s.Throttles = append(s.Throttles, Throttle{ID: 3})
	s.Backups = []Schedule{{Enabled: true, Executions: []Execution{{LocalDeleted: true}}}}
	cleanupInstance(&s, request{Now: now.Add(30 * time.Minute)})
	if len(s.Throttles) != 2 || len(s.Backups[0].Executions) != 0 || len(s.Deployments[0].Log) != 3 {
		t.Fatal("cleanup deduplication failed")
	}
	cleanupInstance(&s, request{Now: now.Add(time.Hour)})
	if len(s.Throttles) != 1 {
		t.Fatal("throttle cleanup did not resume")
	}
}

func TestFileAndContainerCleanup(t *testing.T) {
	s := snapshot(t)
	before := snapshot(t)
	server, storage := int64(0), int64(4)
	r := request{Now: now, ServerID: &server, StorageID: &storage, Key: "coolify-file-downloads/file"}
	cleanupUploads(&s, r)
	cleanupKeys(&s, r)
	deleteDownload(&s, r)
	if !reflect.DeepEqual(s.Uploads, before.Uploads[1:]) || !reflect.DeepEqual(s.KeyFiles, before.KeyFiles[2:]) || !reflect.DeepEqual(s.Downloads, before.Downloads[1:]) {
		t.Fatal("incorrect cleanup of expired files")
	}
	r.Key = "backups/file"
	deleteDownload(&s, r)
	if !reflect.DeepEqual(s.Downloads, before.Downloads[1:]) {
		t.Fatal("download job removed unrelated backup")
	}
	cleanupInstance(&s, r)
	cleanupContainers(&s, r)
	var ids []string
	for _, c := range s.Containers {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"2", "4", "5", "6", "7", "8", "10"}) {
		t.Fatal("incorrect helper or rclone cleanup", ids)
	}
}

func TestPreviewCleanupRequiresServerOwnership(t *testing.T) {
	server := PreviewServer{ID: 1, IP: "192.0.2.1", Reachable: true, Usable: true, Applications: map[string][]int64{"app": {7}}}
	s := State{Cloud: true, PreviewServers: []PreviewServer{server}, Containers: []Container{
		{ServerID: 1, Name: "open", Labels: "coolify.applicationUuid=app,coolify.pullRequestId=7"},
		{ServerID: 1, Name: "closed", Labels: "coolify.pullRequestId=7,coolify.applicationUuid=app,coolify.pullRequestId=42"},
		{ServerID: 1, Name: "legacy", Labels: "coolify.applicationId=9,com.docker.compose.project=app,coolify.pullRequestId=42"},
		{ServerID: 2, Name: "other", Labels: "coolify.applicationUuid=app,coolify.pullRequestId=42"},
		{ServerID: 1, Name: "foreign", Labels: "coolify.applicationUuid=foreign,coolify.pullRequestId=42"},
		{ServerID: 1, Name: "production", Labels: "coolify.applicationUuid=app,coolify.pullRequestId=0"},
	}}
	cleanupPreviews(&s, request{})
	if len(s.Containers) != 6 {
		t.Fatal("unpaid server processed")
	}
	s.PreviewServers[0].Paid = true
	cleanupPreviews(&s, request{})
	var names []string
	for _, c := range s.Containers {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"open", "other", "foreign", "production"}) {
		t.Fatal("incorrect preview cleanup", names)
	}
}

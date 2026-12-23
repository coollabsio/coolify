package jobgit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestWatchAndSkipDecisionsMatchPHP(t *testing.T) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	ref, err := exec.Command("php", "testdata/watch.php").Output()
	if err != nil {
		t.Fatal(err)
	}
	var expected [][2]bool
	data, err := os.ReadFile("testdata/watch.json")
	var cases [][4]json.RawMessage
	if err != nil || json.Unmarshal(data, &cases) != nil || json.Unmarshal(ref, &expected) != nil || len(expected) != len(cases) || len(cases) == 0 {
		t.Fatal("invalid PHP comparison data")
	}
	for i, row := range cases {
		fork := false
		in := webhookInput{Deployable: true, Action: "opened", PR: 1, Fork: &fork, Commit: "abc"}
		for k, field := range []any{&in.Watch, &in.Files, &in.Title, &in.Message} {
			if err := json.Unmarshal(row[k], field); err != nil {
				t.Fatal(err)
			}
		}
		_, steps, err := webhook(in, previewState{}, time.Time{})
		if err != nil || len(steps) == 0 {
			t.Fatal("missing webhook plan")
		}
		skipped := steps[0].action == "skipped_deployment"
		marker := skipped && strings.Contains(steps[0].body.(update)["commit_message"].(string), "skip marker")
		if triggered(in.Watch, in.Files) != expected[i][0] || skipped != (!expected[i][0] || expected[i][1]) || marker != expected[i][1] {
			t.Errorf("different decision for case %d", i)
		}
	}
}

func TestDeploymentUsesDeployedRef(t *testing.T) {
	for _, c := range []struct{ head, commit, expected string }{
		{"ACME/shop", "aaa111", "feature/cart"},
		{"acme/shop", "old999", "old999"},
		{"another/shop", "HEAD", "aaa111"},
		{"another/shop", "old999", "old999"},
	} {
		in := deploymentInput{Status: "finished", Name: "web", Permission: "write", PR: 7, HeadRepository: c.head, Repository: "acme/shop", HeadRef: "feature/cart", Commit: c.commit, HeadSHA: "aaa111", CreatedID: 555}
		_, steps, err := syncDeployment(in, deploymentState{}, time.Time{})
		if err != nil || len(steps) != 2 {
			t.Fatal("missing deployment plan")
		}
		body := steps[0].body.(update)
		if body["ref"] != c.expected || body["environment"] != "web (preview)" || body["transient_environment"] != true || body["production_environment"] != false {
			t.Errorf("wrong deployment for %#v", c)
		}
	}
	for _, status := range []string{"queued", "failed", "cancelled-by-user", "skipped"} {
		_, steps, err := syncDeployment(deploymentInput{Status: status, Permission: "write"}, deploymentState{}, time.Time{})
		if err != nil || len(steps) != 0 {
			t.Errorf("unexpected deployment for %s", status)
		}
	}
}

func TestWorker(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires scripts/test-laravel-go")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := fmt.Sprintf("job_pilot_%x", suffix)
	handlers := map[string]jobqueue.Handler{"SyncGithubDeploymentJob": SyncGithubDeploymentJob, "GithubAppPermissionJob": GithubAppPermissionJob, "ProcessGithubPullRequestWebhook": ProcessGithubPullRequestWebhook, "ApplicationPullRequestUpdateJob": ApplicationPullRequestUpdateJob}
	queue, err := jobqueue.Open(ctx, dsn, schema, handlers)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	if err := queue.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("SET search_path TO " + schema)
	data, err := os.ReadFile("testdata/input.json")
	if err != nil {
		t.Fatal(err)
	}
	run(`INSERT INTO jobgit_fixtures(id,team_id,kind,input,state)
 SELECT (item->>0)::bigint,0,item->>1,item->2,item->3 FROM jsonb_array_elements($1::jsonb) item`, data)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	attempts := 0
	work := func(id, team int, expected string) {
		t.Helper()
		var kind string
		if err := db.QueryRow(ctx, "SELECT kind FROM jobgit_fixtures WHERE id=$1", id).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		attempts++
		req := jobqueue.Job{Kind: kind, Key: fmt.Sprint(attempts), Payload: json.RawMessage(fmt.Sprintf(`{"team_id":%d,"fixture_id":%d}`, team, id)), AvailableAt: now, MaxAttempts: 1}
		if _, err := queue.Enqueue(ctx, req); err != nil {
			t.Fatal(err)
		}
		result, err := queue.Work(ctx, now)
		if err != nil || result.State != expected {
			t.Fatalf("fixture %d: unexpected result %+v %v", id, result, err)
		}
	}
	check := func(id int, wantState string, wantActions ...string) {
		t.Helper()
		var matches bool
		var actions []string
		if err := db.QueryRow(ctx, `SELECT state @> $2::jsonb, ARRAY(SELECT action FROM jobgit_captures WHERE fixture_id=$1 ORDER BY id) FROM jobgit_fixtures WHERE id=$1`, id, wantState).Scan(&matches, &actions); err != nil {
			t.Fatal(err)
		}
		if !matches || strings.Join(actions, ",") != strings.Join(wantActions, ",") {
			t.Fatalf("fixture %d state matched: %v, captures %v", id, matches, actions)
		}
	}
	work(1, 99, "failed")
	check(1, "{}")
	work(1, 0, "finished")
	work(1, 0, "finished")
	check(1, `{"github_deployment_state":"in_progress","github_deployment_id":555}`, "create_deployment", "deployment_status")
	run(`UPDATE jobgit_fixtures SET input=input || '{"status":"finished"}' WHERE id=1`)
	work(1, 0, "finished")
	check(1, `{"github_deployment_state":"success"}`, "create_deployment", "deployment_status", "deployment_status")
	var matches bool
	if err := db.QueryRow(ctx, `SELECT jsonb_agg(body ORDER BY id) = '[
 {"ref":"main","environment":"web","description":"Coolify deployment","auto_merge":false,"required_contexts":[],"transient_environment":false,"production_environment":true},
 {"id":555,"data":{"state":"in_progress","description":"Deploying with Coolify.","log_url":"https://coolify.example.com/deployment/1"}},
 {"id":555,"data":{"state":"success","description":"Deployed with Coolify.","log_url":"https://coolify.example.com/deployment/1","environment_url":"https://shop.example.com"}}
 ]'::jsonb FROM jobgit_captures WHERE fixture_id=1`).Scan(&matches); err != nil || !matches {
		t.Fatal("status bodies differ from PHP deployment contract")
	}
	work(2, 0, "finished")
	check(2, `{"deployments":"read","installation_account":"shop","contents":"read","webhook_events":["push"]}`)
	work(3, 0, "finished")
	check(3, "{}", "skipped_deployment")
	run(`UPDATE jobgit_fixtures SET input=input || '{"public_previews":true}',state='{"pending_approval_commit":"old999"}' WHERE id=3`)
	work(3, 0, "finished")
	check(3, `{"exists":true,"is_same_repository":false,"is_fork_pull_request":true,"pending_approval_commit":null}`, "skipped_deployment", "create_preview", "queue_application_deployment")
	run(`UPDATE jobgit_fixtures SET input=input || '{"action":"closed"}' WHERE id=3`)
	work(3, 0, "finished")
	check(3, `{"exists":false}`, "skipped_deployment", "create_preview", "queue_application_deployment", "closed_update", "cleanup_preview")
	work(4, 0, "finished")
	check(4, `{"comment_id":123}`, "update_comment", "create_comment")
	var body string
	if err := db.QueryRow(ctx, `SELECT body->>'body' FROM jobgit_captures WHERE fixture_id=4 AND action='create_comment'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "The preview deployment for **web** is ready. 🟢\n\n[Open Preview](https://example.test) | Image scan: passed. [Open in Coolify](https://example.test/deploy)\n\n[Open Build Logs](https://example.test/deploy) | [Open Application Logs](https://example.test/logs)\n\n\nLast updated at: 2026-01-01 12:00:00 CET" {
		t.Fatal("wrong comment body")
	}
	work(5, 0, "finished")
	run(`UPDATE jobgit_fixtures SET input=input || '{"deactivate":false,"status":"in_progress"}' WHERE id=5`)
	work(5, 0, "finished")
	check(5, `{"github_deployment_state":"inactive"}`)
	work(6, 0, "failed")
	check(6, "{}")
}

func TestDeploymentEnvironmentWidth(t *testing.T) {
	in := deploymentInput{Permission: "write", Name: strings.Repeat("界", 127) + " abc", Status: "in_progress", Branch: "main", CreatedID: 10}
	_, steps, err := syncDeployment(in, deploymentState{}, time.Time{})
	if err != nil || len(steps) != 2 || steps[0].body.(update)["environment"] != strings.Repeat("界", 127) {
		t.Fatal("environment exceeds the Laravel display width limit or contains trailing spaces")
	}
}

func TestWebhookUnknownFilesAndOrigin(t *testing.T) {
	event := webhookInput{Deployable: true, Action: "synchronize", Commit: "aabbcc", PR: 7, Watch: []string{"src/**"}}
	if _, steps, err := webhook(event, previewState{}, time.Time{}); err == nil || len(steps) != 0 {
		t.Fatal("unresolved fork origin should fail")
	}
	fork := false
	event.Fork = &fork
	changes, steps, err := webhook(event, previewState{Exists: true, Pending: "aabbcc"}, time.Time{})
	if err != nil || len(steps) != 1 || steps[0].action != "queue_application_deployment" {
		t.Fatal("unknown files should bypass the watch filter")
	}
	if _, changed := changes["pending_approval_commit"]; changed {
		t.Fatal("the pending commit must survive repeated events")
	}
	event.Files = []string{}
	_, steps, err = webhook(event, previewState{}, time.Time{})
	if err != nil || len(steps) != 1 || steps[0].action != "skipped_deployment" {
		t.Fatal("an empty file set must not trigger a preview")
	}
}

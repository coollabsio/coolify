package jobsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestChannelsAndVersionFloor(t *testing.T) {
	var data channels
	if err := json.Unmarshal([]byte(`{"stable":{"coolify":{"version":"4.5.0"}},"preview":{"coolify":{"version":"4.6.0-rc.3"}},"nightly":{"coolify":{"version":"4.6.0-rc.3.20261201.2"}}}`), &data); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ running, channel, previous, want string }{
		{"4.5.0", "preview", "", "4.6.0-rc.3"},
		{"4.5.0", "stable", "", "4.5.0"},
		{"4.6.0-rc.3.20261130.1", "stable", "nightly", "4.6.0-rc.3.20261201.2"},
		{"4.5.0-rc.1", "stable", "nightly", "4.5.0"},
		{"4.5.0", "custom", "", "4.5.0"},
	} {
		got := data.newest(c.running, c.channel, c.previous)
		if got.Coolify.Version != c.want {
			t.Errorf("%+v got %q", c, got.Coolify.Version)
		}
	}
	if newer("4.6.0-rc.3", "4.6.0") || !newer("4.6.0", "4.6.0-rc.3") || !newer("3.10.0", "3.9.9") || !newer("4.6.0-rc.10", "4.6.0-rc.9") {
		t.Fatal("wrong ordering for releases")
	}
}

func TestAutomaticUpdateOutcomes(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := instance{running: "4.6.1", target: "4.7.0"}
	for _, c := range []struct {
		age          int
		status, want string
	}{
		{30, "", ""},
		{31, "", "timeout"},
		{31, "3|pulling images|2025-12-31T23:45:00Z", ""},
		{31, "3|pulling images|2025-12-31T23:44:59Z", "timeout"},
		{10, "error|older attempt|2025-12-31T23:45:00Z", ""},
		{10, "error|failed|2025-12-31T23:50:00Z", "error"},
	} {
		started := now.Add(-time.Duration(c.age) * time.Minute)
		s.started = &started
		if got := s.outcome(now, c.status); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
	s.target = "4.6.0"
	if s.outcome(now, "") != "finished" {
		t.Fatal("did not detect completed update")
	}
}

func TestTemplateChannel(t *testing.T) {
	for version, want := range map[string]string{"4.6.0": "stable", "4.6.0-alpha.1": "nightly", "4.6.0-rc.2": "preview", "4.6.0-beta.2.20261201.3": "nightly", "pr-44": "", "4.6.0-beta.2.2026120.3": ""} {
		if got := templateChannel(version); got != want {
			t.Errorf("%s channel %q, want %q", version, got, want)
		}
	}
}

func TestProxyVersionWarnings(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	branches := map[string]string{"v3.6": "3.6.3", "v3.9": "3.9.1", "v3.10": "3.10.2"}
	for _, c := range []struct{ version, label, image, detected, kind, latest, target string }{
		{"3.6.1", "", "traefik:v3.6", "3.6.1", "minor_upgrade", "3.10.2", "v3.10"},
		{"", "", "traefik:v3.5.0", "v3.5.0", "minor_upgrade", "3.10.2", "v3.10"},
		{"", "v3.10.1", "traefik:v3.10", "3.10.1", "patch_update", "3.10.2", ""},
		{"3.10.2", "", "traefik:3.10.2", "3.10.2", "", "", ""},
		{"3.6.1", "", "traefik:latest", "3.6.1", "", "", ""},
		{"3.6.1", "", "", "3.6.1", "", "", ""},
		{"", "", "traefik:v3.6", "v3.6", "", "", ""},
	} {
		input := probe{Version: c.version, Label: c.label, Image: c.image, Branches: branches}
		detected, warning := input.inspect(now)
		if detected != c.detected || (warning == nil) != (c.kind == "") || (warning != nil && (warning.Type != c.kind || warning.Latest != c.latest || warning.Target != c.target)) {
			t.Errorf("%+v got %q %+v", c, detected, warning)
		}
	}
}

func TestSyncJobs(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	ctx := t.Context()
	handlers := map[string]jobqueue.Handler{"PullChangelog": PullChangelog, "PullTemplatesFromCDN": PullTemplatesFromCDN, "CheckForUpdatesJob": CheckForUpdatesJob, "CheckHelperImageJob": CheckHelperImageJob, "CheckTraefikVersionJob": CheckTraefikVersionJob, "CheckTraefikVersionForServerJob": CheckTraefikVersionForServerJob}
	q, err := jobqueue.Open(ctx, dsn, schema, handlers)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	name := pgx.Identifier{schema}.Sanitize()
	if err = q.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "DROP SCHEMA "+name+" CASCADE")
	execute := func(query string) {
		t.Helper()
		if _, err := conn.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	execute("SET search_path TO " + name)
	check := func(query string) {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, query).Scan(&ok); err != nil || !ok {
			t.Fatalf("expected %s: %v", query, err)
		}
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := 0
	run := func(kind, payload string) {
		t.Helper()
		n++
		if _, err := q.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: fmt.Sprint(n), Payload: json.RawMessage(payload), AvailableAt: now}); err != nil {
			t.Fatal(err)
		}
		if res, err := q.Work(ctx, now); err != nil || res.State != "finished" {
			t.Fatalf("%s: %+v %v", kind, res, err)
		}
	}
	execute(`INSERT INTO jobsync_instance(running,channel,helper_version,pins) VALUES ('4.6.0','stable','1.0.10','{"helper":{"v1":{"version":"1.0.19"}},"traefik":{"v3.6":{"version":"3.6.5"}}}')`)
	run("CheckHelperImageJob", "{}")
	check("SELECT helper_version='1.0.19' FROM jobsync_instance")
	run("CheckForUpdatesJob", `{"status":200,"body":{"stable":{"coolify":{"version":"4.7.0"},"helper":{"version":"1.0.22"}}}}`)
	run("CheckForUpdatesJob", `{"status":200,"body":{"stable":{"coolify":{"version":"4.6.0"},"helper":{"version":"1.0.23"}}}}`)
	run("CheckForUpdatesJob", `{"status":503}`)
	check("SELECT available AND helper_version='1.0.22' AND cached#>>'{stable,coolify,version}'='4.7.0' FROM jobsync_instance")
	check("SELECT count(*)=2 FROM jobsync_effects WHERE kind='CheckTraefikVersionJob'")
	execute("UPDATE jobsync_instance SET target='4.6.0',started='2025-12-31T23:00:00Z'")
	run("CheckForUpdatesJob", `{"status":503}`)
	run("CheckForUpdatesJob", `{"status":503}`)
	check("SELECT target IS NULL AND started IS NULL FROM jobsync_instance")
	check("SELECT count(*)=1 AND bool_and(payload->>'result'='finished') FROM jobsync_effects WHERE kind='GeneralNotification'")
	execute("UPDATE jobsync_instance SET channel='custom'")
	run("CheckForUpdatesJob", `{"status":200,"body":{"stable":{"coolify":{"version":"4.7.0"}}}}`)
	check("SELECT NOT available AND helper_version='1.0.22' FROM jobsync_instance")
	const templates = `{"nginx":{"name":"nginx"}}`
	run("PullTemplatesFromCDN", `{"status":200,"body":`+templates+`}`)
	run("PullTemplatesFromCDN", `{"status":200,"body":[]}`)
	run("PullTemplatesFromCDN", `{"status":200,"body":{}}`)
	run("PullTemplatesFromCDN", `{"status":200,"body":{"0":"invalid"}}`)
	check("SELECT count(*)=1 AND bool_and(payload->>'channel'='stable') FROM jobsync_effects WHERE kind='templates'")
	const changelog = `[{"draft":true},{"tag_name":"older","draft":false,"name":"","body":"","published_at":"2026-01-02T00:00:00+02:00"},{"tag_name":"newer","draft":false,"name":null,"body":null,"published_at":"2026-01-03T00:00:00Z"}]`
	run("PullChangelog", `{"status":200,"body":`+changelog+`}`)
	t.Run("PHP file and cache parity", func(t *testing.T) {
		if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
			t.Skip("requires Composer dependencies")
		}
		input, err := json.Marshal(map[string]any{"now": now, "version": "4.6.0", "templates": json.RawMessage(templates), "changelog": json.RawMessage(changelog)})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("php", "testdata/cdn.php")
		cmd.Stdin = bytes.NewReader(input)
		expected, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var match bool
		if err := conn.QueryRow(ctx, `SELECT jsonb_build_object(
 'files',jsonb_build_object((c.payload->>'month')||'.json',c.payload-'month','templates.json',t.payload->'templates'),
 'shared',t.payload->'templates','fetched_at',t.payload->'fetched_at')=$1::jsonb
 FROM jobsync_effects c CROSS JOIN jobsync_effects t WHERE c.kind='changelog' AND t.kind='templates'`, expected).Scan(&match); err != nil || !match {
			t.Fatalf("file or cache differs from PHP: %v", err)
		}
	})
	check("SELECT payload->>'month'='2026-01' AND payload#>>'{entries,0,title}'='newer' AND payload#>>'{entries,1,content}'='No release notes available.' AND jsonb_array_length(payload->'entries')=2 FROM jobsync_effects WHERE kind='changelog'")
	execute(`INSERT INTO jobsync_servers(id,team_id,proxy,status,reachable,usable,detected) VALUES (0,0,'TRAEFIK','running',true,true,null),(1,2,'CADDY','running',true,true,'1.2.3'),(2,2,'TRAEFIK','running',false,true,null)`)
	run("CheckTraefikVersionJob", "{}")
	check("SELECT detected IS NULL FROM jobsync_servers WHERE id=1")
	check("SELECT count(*)=1 AND bool_and(payload#>>'{branches,v3.6}'='3.6.5') FROM jobsync_effects WHERE kind='CheckTraefikVersionForServerJob'")
	for _, target := range []string{"3.6.5", "3.6.6"} {
		run("CheckTraefikVersionForServerJob", `{"server_id":0,"team_id":0,"version":"3.5.5","image":"traefik:v3.5","branches":{"v3.6":"`+target+`"}}`)
	}
	check("SELECT count(*)=1 FROM jobsync_effects WHERE kind='TraefikVersionOutdated'")
	check("SELECT outdated->>'latest'='3.6.6' FROM jobsync_servers WHERE id=0")
	check("SELECT count(*)=2 FROM jobsync_effects WHERE kind='ProxyStatusChangedUI'")
	if _, err := q.Enqueue(ctx, jobqueue.Job{Kind: "CheckTraefikVersionForServerJob", Key: "foreign", Payload: json.RawMessage(`{"server_id":0,"team_id":2}`), AvailableAt: now}); err != nil {
		t.Fatal(err)
	}
	if res, err := q.Work(ctx, now); err != nil || res.State != "failed" {
		t.Fatalf("foreign job: %+v %v", res, err)
	}
	check("SELECT outdated->>'latest'='3.6.6' FROM jobsync_servers WHERE id=0")
	execute("UPDATE jobsync_servers SET status='exited' WHERE id=0")
	run("CheckTraefikVersionForServerJob", `{"server_id":0,"team_id":0}`)
	check("SELECT detected IS NULL AND outdated IS NULL FROM jobsync_servers WHERE id=0")
	check("SELECT count(*)=2 FROM jobsync_effects WHERE kind='ProxyStatusChangedUI'")
}

package jobhealth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestQueuedHealthJobs(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	ctx := t.Context()
	queue, err := jobqueue.Open(ctx, dsn, schema, map[string]jobqueue.Handler{
		"ServerCloudProviderStatusCheckJob": ServerCloudProviderStatusCheckJob,
		"ServerStorageCheckJob":             ServerStorageCheckJob,
		"ServerStorageSaveJob":              ServerStorageSaveJob,
		"ServerLimitCheckJob":               ServerLimitCheckJob,
		"ServerConnectionCheckJob":          ServerConnectionCheckJob,
		"ServerCheckJob":                    ServerCheckJob,
		"RefreshDefaultRedirectJob":         RefreshDefaultRedirectJob,
		"CheckAndStartSentinelJob":          CheckAndStartSentinelJob,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	quoted := pgx.Identifier{schema}.Sanitize()
	defer func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	exec := func(query string) {
		t.Helper()
		if _, err := conn.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(query string) {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, query).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected state in %s: %v", query, err)
		}
	}
	if err = queue.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	exec("SET search_path TO " + quoted)
	exec(`
 INSERT INTO jobhealth_teams VALUES (0,1),(3,0);
 INSERT INTO jobhealth_servers(id,team_id,created_at,state,observation) VALUES
 (0,0,'2026-01-01','{"proxy_type":"TRAEFIK","sentinel_enabled":true}',
 '{"attempts":["connected"],"docker_json":"{\u0022Server\u0022:{\u0022Version\u0022:\u002228.0.1\u0022}}","containers":{"/coolify-proxy":"running"},"outdated_redirect_hash":"new","disk_usage":89,"sentinel_status":"running (unhealthy)"}'),
 (1,0,'2026-01-02','{}','{}'),
 (2,0,'2026-01-03','{}','{}'),
 (3,3,'2026-01-04','{}','{}');
 UPDATE jobhealth_servers SET transferred=true,force_disabled=true WHERE id=2;
 INSERT INTO jobhealth_volumes(id,team_id,save_results) VALUES (9,0,'{true,false}'),(10,3,'{true}');
 `)
	seq := 0
	check := func(kind, input, outcome string, want ...string) {
		t.Helper()
		seq++
		enqueued, err := queue.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: strconv.Itoa(seq), AvailableAt: now, Payload: json.RawMessage(input)})
		if err != nil {
			t.Fatal(err)
		}
		result, err := queue.Work(ctx, now)
		if err != nil || result.ID != enqueued.ID || result.State != outcome {
			t.Fatalf("%s outcome %v %v", kind, result, err)
		}
		var effects []string
		if err := conn.QueryRow(ctx, `SELECT ARRAY(SELECT kind FROM jobhealth_effects WHERE job_id=$1 ORDER BY id)`, result.ID).Scan(&effects); err != nil || !slices.Equal(effects, want) {
			t.Fatalf("%s effects %v, want %v (%v)", kind, effects, want, err)
		}
	}
	const root = `{"team_id":0,"server_id":0}`
	check("ServerConnectionCheckJob", `{"server_id":0}`, "failed")
	check("ServerConnectionCheckJob", `{"team_id":3,"server_id":0}`, "failed")
	check("ServerConnectionCheckJob", root, "finished", "ServerReachabilityChanged")
	assert(`SELECT state->>'docker_version'='28.0.1' AND state->>'disk_threshold'='80' FROM jobhealth_servers WHERE id=0`)
	check("ServerStorageCheckJob", root, "finished", "HighDiskUsage")
	check("ServerStorageCheckJob", root, "finished")
	check("ServerCheckJob", root, "finished", "GetContainersStatus", "CheckAndStartSentinelJob", "RefreshDefaultRedirectJob")
	check("CheckAndStartSentinelJob", root, "finished", "SentinelUnhealthy", "StartSentinel")
	const redirect = `{"team_id":0,"server_id":0,"claimed_hash":"new"}`
	check("RefreshDefaultRedirectJob", redirect, "failed")
	assert(`SELECT state->'redirect_claims' ? 'new' FROM jobhealth_servers WHERE id=0`)
	exec(`UPDATE jobhealth_servers SET observation='{"redirect_saved":true}' WHERE id=0`)
	check("RefreshDefaultRedirectJob", redirect, "finished", "SetupDefaultRedirect")
	assert(`SELECT state->'redirect_claims'='{}'::jsonb FROM jobhealth_servers WHERE id=0`)

	const save = `{"team_id":0,"volume_id":9}`
	check("ServerStorageSaveJob", save, "failed")
	check("ServerStorageSaveJob", `{"team_id":0,"volume_id":10}`, "failed")
	assert(`SELECT bool_and(pending_initialization) FROM jobhealth_volumes`)
	exec(`UPDATE jobhealth_volumes SET save_results='{true,true}' WHERE id=9`)
	check("ServerStorageSaveJob", save, "finished", "SaveStorageOnServer", "SaveStorageOnServer")
	assert(`SELECT NOT pending_initialization FROM jobhealth_volumes WHERE id=9`)

	check("ServerLimitCheckJob", `{"team_id":0}`, "finished", "RemoveCachedSshKey", "ForceDisabled")
	assert(`SELECT array_agg(id ORDER BY id) = ARRAY[1,2]::bigint[] FROM jobhealth_servers WHERE force_disabled`)
	exec(`UPDATE jobhealth_teams SET server_limit=2 WHERE id=0`)
	check("ServerLimitCheckJob", `{"team_id":0}`, "finished", "ForceEnabled")
	assert(`SELECT array_agg(id) = ARRAY[2]::bigint[] FROM jobhealth_servers WHERE force_disabled`)

	exec(`UPDATE jobhealth_servers SET state='{"provider":"vultr","provider_linked":true,"placeholder_ip":true}',
 observation='{"provider":{"name":"vultr","code":200,"status":"active","power_status":"stopped","assigned_ip":true}}' WHERE id IN (1,2)`)
	check("ServerCloudProviderStatusCheckJob", `{"team_id":0,"server_id":1}`, "finished", "ForgetSshHostKey")
	check("ServerCloudProviderStatusCheckJob", `{"team_id":0,"server_id":1}`, "finished")
	check("ServerCloudProviderStatusCheckJob", `{"team_id":0,"server_id":2}`, "finished")
	assert(`SELECT state->>'provider_status'='stopped' AND state->>'placeholder_ip'='false' AND state->>'is_reachable'='false' FROM jobhealth_servers WHERE id=1`)
	assert(`SELECT state->>'placeholder_ip'='true' FROM jobhealth_servers WHERE id=2`)
}

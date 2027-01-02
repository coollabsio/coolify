package servers_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"app/handlers/api/servers"
	"app/internal/access"
	"app/internal/api"
	"app/internal/scopes"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestServerResources(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
    CREATE TEMP TABLE servers(id bigint,uuid text,team_id bigint,deleted_at timestamp);
    CREATE TEMP TABLE projects(id bigint, uuid text, team_id bigint);
    CREATE TEMP TABLE environments(id bigint, uuid text, project_id bigint);
    CREATE TEMP TABLE standalone_dockers(id bigint, server_id bigint);
    CREATE TEMP TABLE swarm_dockers(LIKE standalone_dockers);
    CREATE TEMP TABLE additional_destinations(server_id bigint,application_id bigint,status text);
    CREATE TEMP TABLE applications(id bigint,uuid text,environment_id bigint,status text,destination_type text,destination_id bigint,
        name text,created_at timestamp,updated_at timestamp,deleted_at timestamp);
    CREATE TEMP TABLE standalone_postgresqls (LIKE applications);
    CREATE TEMP TABLE standalone_mysqls (LIKE applications);
    CREATE TEMP TABLE standalone_mariadbs (LIKE applications);
    CREATE TEMP TABLE standalone_mongodbs (LIKE applications);
    CREATE TEMP TABLE standalone_redis (LIKE applications);
    CREATE TEMP TABLE standalone_keydbs (LIKE applications);
    CREATE TEMP TABLE standalone_dragonflies (LIKE applications);
    CREATE TEMP TABLE standalone_clickhouses (LIKE applications);
    CREATE TEMP TABLE standalone_influxdbs (LIKE applications);
    CREATE TEMP TABLE standalone_sqlites (LIKE applications);
    CREATE TEMP TABLE services(id bigint,uuid text,environment_id bigint,server_id bigint,name text,created_at timestamp,updated_at timestamp,deleted_at timestamp);
    CREATE TEMP TABLE service_applications(service_id bigint,status text,exclude_from_status boolean,is_removed_from_compose boolean,deleted_at timestamp);
    CREATE TEMP TABLE service_databases(LIKE service_applications);
    CREATE TEMP TABLE activity_log(properties jsonb,created_at timestamp,updated_at timestamp);
    INSERT INTO servers VALUES (0,'local',0),(1,'remote',0),(2,'foreign',2);
    INSERT INTO projects VALUES (1,'p',0),(2,'other',2);
    INSERT INTO environments VALUES (1,'dev',1),(2,'private',2);
    INSERT INTO standalone_dockers VALUES (1,0);
    INSERT INTO swarm_dockers VALUES (1,1);
    INSERT INTO applications VALUES
       (1,'a',1,'running (healthy)','App\Models\StandaloneDocker',1,'app'),
       (2,'b',1,'running:healthy','App\Models\SwarmDocker',1,'replica'),
       (3,'c',1,'exited','App\Models\SwarmDocker',1,'elsewhere'),
       (4,'d',2,'exited','App\Models\StandaloneDocker',1,'foreign team');
    INSERT INTO additional_destinations VALUES (0,2,'exited:unhealthy');
    INSERT INTO standalone_postgresqls VALUES
       (0,'system',1,'exited','App\Models\StandaloneDocker',1,'instance'),
       (1,'db',1,'exited','App\Models\StandaloneDocker',1,'database');
    INSERT INTO services VALUES (1,'s',1,0,'compose'),(2,'x',1,0,'excluded'),(3,'q',1,0,'queued');
    INSERT INTO service_applications VALUES (1,'running:healthy',false,false),(2,'running:healthy',true,false),(2,'exited',false,true);
    INSERT INTO service_databases VALUES (1,'exited',false,false);
    INSERT INTO activity_log VALUES ('{"type_uuid":"q","status":"queued"}',CURRENT_TIMESTAMP AT TIME ZONE 'UTC');
    `); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		layers [][]scopes.Location
		want   []string
	}{
		{"whole team", nil, []string{"a running:healthy", "b degraded:unhealthy", "db exited:unhealthy", "s degraded:unhealthy", "x running:healthy:excluded", "q starting:unhealthy"}},
		{"server only", [][]scopes.Location{{}}, []string{}},
		{"intersection", [][]scopes.Location{{{Project: "p"}}, {{Project: "p", Environment: "dev", Resource: "a"}}}, []string{"a running:healthy"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/v1/servers/local/resources", nil)
			r.SetPathValue("uuid", "local")
			servers.Resources(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: access.Principal{TeamID: 0, Layers: tc.layers}})
			var rows []struct{ UUID, Status string }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil || rows == nil {
				t.Fatalf("unexpected response %d %s", w.Code, w.Body)
			}
			got := []string{}
			for _, r := range rows {
				got = append(got, r.UUID+" "+r.Status)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

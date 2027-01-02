package secrets_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"app/database/migrations"
	apisecrets "app/handlers/api/secrets"
	"app/internal/access"
	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/scopes"
)

// The link table cannot enforce the team of a polymorphic resource. An
// inconsistent foreign key must not expose another team's source settings.
func TestManagerRedactsUnavailableLinksAndReadOnlyAccess(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "sqlite:" + filepath.Join(t.TempDir(), "sources.sqlite")
	}
	db, err := database.Open(dsn, database.Options{Connections: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
      CREATE TEMP TABLE projects(id bigint,team_id bigint,uuid text);
      CREATE TEMP TABLE environments(id bigint,project_id bigint,uuid text);
      CREATE TEMP TABLE applications(id bigint,environment_id bigint,uuid text,deleted_at timestamp,config_key text);
      CREATE TEMP TABLE environment_config_links(id bigint,environment_id bigint,suspended_at timestamp);
      CREATE TEMP TABLE environment_integration_token(integration_token_id bigint,environment_id bigint);
      CREATE TEMP TABLE integration_tokens(id bigint,team_id bigint,uuid text,name text,provider text,capabilities json,restrict_to_environments boolean);
      CREATE TEMP TABLE secret_manager_links(id bigint,resourceable_type text,resourceable_id bigint,integration_token_id bigint,name text,settings json);
      INSERT INTO projects VALUES (1,0,'p');
      INSERT INTO environments VALUES (1,1,'env');
      INSERT INTO applications VALUES (1,1,'app',NULL,NULL);
      INSERT INTO integration_tokens VALUES (1,0,'mine','Allowed','vault','["secrets"]',true), (2,1,'other','Foreign','vault','["secrets"]',false);
      INSERT INTO environment_integration_token VALUES (1,1),(1,2);
      INSERT INTO secret_manager_links VALUES (1,'App\Models\Application',1,1,'shared','{"path":"mine"}'), (2,'App\Models\Application',1,2,'default','{"path":"foreign"}');
    `); err != nil {
		t.Fatal(err)
	}
	p := access.Principal{TeamID: 0, Layers: [][]scopes.Location{{{Project: "p", Environment: "env", Resource: "app"}}}}
	r := httptest.NewRequest("GET", "/api/v1/applications/app/secret-manager", nil)
	r.SetPathValue("uuid", "app")
	check := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		apisecrets.Application(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: p})
		var got, expected any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("status %d response %s, want %s", w.Code, w.Body.String(), want)
		}
	}
	const hidden = `"available":false,"integration_token_uuid":null,"provider":null,"settings":null`
	const reader = `"available":true,"integration_token_uuid":null,"provider":"vault","settings":null`
	const writer = `"available":true,"integration_token_uuid":"mine","provider":"vault","settings":{"path":"mine"}`
	const start = `{"name":"shared","linked":true,`
	const links = `,"sources":[{"name":"default",` + hidden + `},{"name":"shared",`
	const end = `}],"available_tokens":[]}`
	r.URL.RawQuery = "name=shared"
	check(start + reader + links + reader + end)
	p.Admin = true
	check(start + writer + links + writer + `}],"available_tokens":[{"uuid":"mine","name":"Allowed","provider":"vault"}]}`)
	if _, err := db.Exec("UPDATE applications SET config_key='web'; INSERT INTO environment_config_links VALUES(1,1,NULL)"); err != nil {
		t.Fatal(err)
	}
	check(start + reader + links + reader + end)
	if _, err := db.Exec("DELETE FROM environment_integration_token WHERE environment_id=1; DELETE FROM environment_config_links"); err != nil {
		t.Fatal(err)
	}
	check(start + hidden + links + hidden + end)
	write := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	for _, tc := range []struct {
		handler      apiwrite.Handler
		method, body string
		status       int
		message      string
	}{
		{apisecrets.SetSecretSource("application"), "PATCH", `{"integration_token_uuid":"mine"}`, 404, "Secret manager integration token not found."},
		{apisecrets.SecretKeys("application"), "GET", "", 400, "Could not fetch keys: This secret manager is unavailable in this environment."},
	} {
		request := httptest.NewRequest(tc.method, r.URL.String(), strings.NewReader(tc.body))
		request.SetPathValue("uuid", "app")
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		write.Handle(tc.handler)(response, request, p)
		if response.Code != tc.status || strings.TrimSpace(response.Body.String()) != `{"message":"`+tc.message+`"}` {
			t.Errorf("%s: %d %s", tc.method, response.Code, response.Body.String())
		}
	}
	p.Layers[0][0].Resource = "another"
	w := httptest.NewRecorder()
	apisecrets.Application(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: p})
	if w.Code != 404 {
		t.Fatal("ungranted application was visible")
	}
}

func TestDatabaseManagerReadsInfluxDBWithoutConfigKey(t *testing.T) {
	address := "sqlite:" + filepath.Join(t.TempDir(), "database.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
 INSERT INTO teams(id,name) VALUES(1,'team');
 INSERT INTO projects(id,uuid,name,team_id) VALUES(1,'project','project',1);
 INSERT INTO environments(id,uuid,name,project_id) VALUES(1,'env','env',1);
 INSERT INTO standalone_influxdbs(id,uuid,name,environment_id,destination_type,destination_id,influxdb_admin_password,influxdb_admin_token)
 VALUES(1,'db','db',1,'App\Models\StandaloneDocker',1,'test','test');
 INSERT INTO integration_tokens(id,uuid,team_id,provider,name,token,capabilities) VALUES(1,'token',1,'vault','Vault','test','["secrets"]');
 INSERT INTO secret_manager_links(uuid,resourceable_type,resourceable_id,integration_token_id) VALUES('link','App\Models\StandaloneInfluxdb',1,1);`); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/v1/databases/db/secret-manager", nil)
	r.SetPathValue("uuid", "db")
	w := httptest.NewRecorder()
	apisecrets.Database(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: access.Principal{TeamID: 1, Admin: true}})
	var data struct {
		Linked, Available bool
		Token             string `json:"integration_token_uuid"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || !data.Linked || !data.Available || data.Token != "token" {
		t.Fatalf("database source: %d %s", w.Code, w.Body.String())
	}
}

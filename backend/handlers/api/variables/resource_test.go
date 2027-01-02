package variables

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

const originalCompose = "services:\n  web:\n    environment: {TOKEN: $TOKEN}\n"

func testAPI(t *testing.T) *apiwrite.Service {
	t.Helper()
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []sqltext.SQL{
		"INSERT INTO users (id,email) VALUES (1,'owner@example.com')",
		"INSERT INTO instance_settings (id,fqdn) VALUES (0,'https://taken.invalid')",
		"INSERT INTO teams (id,name) VALUES (1,'team')",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)",
		"INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id) VALUES (1,'server','server','192.0.2.1',1,1)",
		"INSERT INTO server_settings (server_id) VALUES (1)",
		"INSERT INTO standalone_dockers (id,name,uuid,network,server_id) VALUES (1,'docker','docker','coolify',1)",
	} {
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), "INSERT INTO services (uuid,name,environment_id,server_id,destination_id,destination_type,compose_parsing_version,docker_compose,docker_compose_raw) VALUES ('svc','original',1,1,1,'App\\Models\\StandaloneDocker',$1,$2,$2)", "4", originalCompose); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO environment_variables (uuid,key,value,is_required,resourceable_type,resourceable_id) VALUES ('var','TOKEN',$1,true,'App\Models\Service',1)`, key.EncryptString(`s:5:"saved";`)); err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close() // A failed cache flush must not require a Redis server.
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
}

func TestProtectComposeVariable(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		handler            apiwrite.Handler
		status             int
	}{
		{"delete", "DELETE", "", Delete("service"), 422},
		{"delete from invalid file", "DELETE", "", Delete("service"), 200},
		{"empty", "PATCH", `{"key":"TOKEN","value":""}`, Update("service"), 422},
		{"bulk null", "PATCH", `{"data":[{"key":"TOKEN","value":null}]}`, Bulk("service"), 422},
		{"keep", "PATCH", `{"key":"TOKEN","comment":"new"}`, Update("service"), 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := testAPI(t)
			if tc.name == "delete from invalid file" {
				if _, err := api.DB.Exec("UPDATE services SET docker_compose=$1,docker_compose_raw=$1", "services: ["); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest(tc.method, "/api/v1/services/svc/envs", strings.NewReader(tc.body))
			req.SetPathValue("uuid", "svc")
			req.SetPathValue("env_uuid", "var")
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.Handle(tc.handler)(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
			if w.Code != tc.status {
				t.Errorf("status %d: %s", w.Code, w.Body.String())
			}
			if tc.status == 422 && tc.method == "PATCH" && w.Body.String() != `{"message":"Validation failed.","errors":{"value":["Required environment variables cannot be empty."]}}` {
				t.Errorf("required value response %s", w.Body.String())
			}
			if tc.status == 200 {
				return
			}
			var val string
			if err := api.DB.QueryRow("SELECT value FROM environment_variables WHERE uuid='var'").Scan(&val); err != nil {
				t.Fatal(err)
			}
			if got, err := api.Crypt.DecryptString(val); err != nil || got != `s:5:"saved";` {
				t.Fatal("lost required value")
			}
		})
	}
}

func TestCanDeleteDuplicateComposeVariable(t *testing.T) {
	api := testAPI(t)
	if _, err := api.DB.Exec("INSERT INTO environment_variables (uuid,key,resourceable_type,resourceable_id) SELECT 'copy',key,resourceable_type,resourceable_id FROM environment_variables WHERE uuid='var'"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("DELETE", "/api/v1/services/svc/envs/copy", nil)
	req.SetPathValue("uuid", "svc")
	req.SetPathValue("env_uuid", "copy")
	w := httptest.NewRecorder()
	api.Handle(Delete("service"))(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
	var uuid string
	if err := api.DB.QueryRow("SELECT uuid FROM environment_variables WHERE key='TOKEN'").Scan(&uuid); err != nil || uuid != "var" || w.Code != 200 {
		t.Fatalf("status %d, remaining variable %q: %v", w.Code, uuid, err)
	}
}

func TestRefusedBulkUpdateChangesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		refused string
		status  int
		want    string
	}{
		"invalid key":          {`,{"key":"1A","value":"x"}`, 422, "TOKEN:"},
		"model rejects NUL":    {`,{"key":"BAD","value":"a\u0000b"}`, 422, "TOKEN:"},
		"empty required value": {`,{"key":"TOKEN","value":""}`, 422, "TOKEN:"},
		"accepted":             {"", 201, "TOKEN:changed,CREATED:"},
	} {
		t.Run(name, func(t *testing.T) {
			api := testAPI(t)
			req := httptest.NewRequest("PATCH", "/api/v1/services/svc/envs/bulk", strings.NewReader(`{"data":[{"key":"TOKEN","comment":"changed"},{"key":"CREATED","value":"x"}`+tc.refused+`]}`))
			req.SetPathValue("uuid", "svc")
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.Handle(Bulk("service"))(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
			if w.Code != tc.status {
				t.Errorf("status %d: %s", w.Code, w.Body.String())
			}
			var got string
			if err := api.DB.QueryRow("SELECT string_agg(key||':'||COALESCE(comment,''),',' ORDER BY id) FROM environment_variables").Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("variables %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComposeDeleteReferences(t *testing.T) {
	for value, blocked := range map[string]bool{"$TOKEN_HOST": false, "$$TOKEN": false, "$TOKEN/x": true, "${TOKEN}": true, "${TOKEN:-fallback}": true} {
		t.Run(value, func(t *testing.T) {
			api := testAPI(t)
			if _, err := api.DB.Exec("UPDATE services SET docker_compose=$1", "services:\n  web:\n    environment:\n      OTHER: "+value+"\n"); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("DELETE", "/api/v1/services/svc/envs/var", nil)
			req.SetPathValue("uuid", "svc")
			req.SetPathValue("env_uuid", "var")
			w := httptest.NewRecorder()
			api.Handle(Delete("service"))(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
			if blocked {
				if w.Code != 422 || w.Body.String() != `{"message":"Cannot delete environment variable 'TOKEN'. Please remove it from the Docker Compose file first."}` {
					t.Errorf("%d %s", w.Code, w.Body.String())
				}
			} else if w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestServerBuiltIns(t *testing.T) {
	api := testAPI(t)
	if _, err := api.DB.Exec("INSERT INTO shared_environment_variables (id,key,type,server_id,team_id,value) VALUES (10,'COOLIFY_SERVER_UUID','server',1,1,$1),(11,'CUSTOM','server',1,1,$1)", api.Crypt.EncryptString(`s:5:"saved";`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, id, body, message string
		handler                   apiwrite.Handler
	}{
		{"POST", "", `{"key":"COOLIFY_SERVER_NAME"}`, "Cannot create predefined variable.", CreateShared("server")},
		{"PATCH", "11", `{"key":"COOLIFY_SERVER_NAME"}`, "Cannot use the name of a predefined variable.", UpdateShared("server")},
		{"PATCH", "10", `{"value":"other"}`, "Cannot update predefined variable.", UpdateShared("server")},
		{"DELETE", "10", "", "Cannot delete predefined variable.", DeleteShared("server")},
	} {
		req := httptest.NewRequest(tc.method, "/api/v1/servers/server/envs/"+tc.id, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("uuid", "server")
		req.SetPathValue("env_id", tc.id)
		w := httptest.NewRecorder()
		api.Handle(tc.handler)(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
		if w.Code != 422 || w.Body.String() != `{"message":"`+tc.message+`"}` {
			t.Errorf("%s %d %s", tc.method, w.Code, w.Body.String())
		}
	}
}

func TestBulkDeadlockDiscardsFailedWrites(t *testing.T) {
	api := testAPI(t)
	attempt := 0
	err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
		return bulkTransaction(u, func() error {
			attempt++
			if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE environment_variables SET comment=COALESCE(comment,'') || 'saved' WHERE uuid='var'"); err != nil {
				return err
			}
			if attempt < 3 {
				return &pgconn.PgError{Code: "40P01"}
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var comment string
	if err := api.DB.QueryRow("SELECT comment FROM environment_variables WHERE uuid='var'").Scan(&comment); err != nil || comment != "saved" {
		t.Fatalf("after retry: %q, %v", comment, err)
	}
}

func TestBulkValidationBeforeModelWrites(t *testing.T) {
	api := testAPI(t)
	for _, query := range []sqltext.SQL{
		`INSERT INTO applications (id,uuid,name,environment_id,destination_id,destination_type,build_pack,git_repository,git_branch) VALUES (1,'app','app',1,1,'App\Models\StandaloneDocker','nixpacks','https://example.org/app.git','main')`,
		`INSERT INTO application_settings (application_id) VALUES (1)`,
		`INSERT INTO standalone_postgresqls (id,uuid,name,environment_id,destination_id,destination_type,postgres_password) VALUES (1,'db','db',1,1,'App\Models\StandaloneDocker','')`,
		`INSERT INTO environment_variables (uuid,key,value,is_required,is_preview,resourceable_type,resourceable_id) SELECT 'preview',key,value,true,true,'App\Models\Application',1 FROM environment_variables WHERE uuid='var'`,
		`INSERT INTO environment_variables (uuid,key,value,is_required,resourceable_type,resourceable_id) SELECT 'database',key,value,true,'App\Models\StandalonePostgresql',1 FROM environment_variables WHERE uuid='var'`,
	} {
		if _, err := api.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	for kind, uuid := range map[string]string{"application": "app", "service": "svc", "database": "db"} {
		req := httptest.NewRequest("PATCH", "/api/v1/"+kind+"s/"+uuid+"/envs/bulk", strings.NewReader(`{"data":[{"key":"BAD","value":"a\u0000b"},{"key":"TOKEN","value":null,"is_preview":true}]}`))
		req.SetPathValue("uuid", uuid)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(Bulk(kind))(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
		if w.Code != 422 || w.Body.String() != `{"message":"Validation failed.","errors":{"value":["Required environment variables cannot be empty."]}}` {
			t.Errorf("%s %d %s", kind, w.Code, w.Body.String())
		}
	}
}

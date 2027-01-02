package databases

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func databaseAPI(t *testing.T) *apiwrite.Service {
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
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close() // A failed cache flush must not require a Redis server.
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Queue: new(databaseJobs), Debug: true, Crypt: key}
}

type databaseJobs []string

func (j *databaseJobs) Push(_ context.Context, job handoff.Job) error {
	*j = append(*j, job.Class)
	return nil
}

func requestDatabase(t *testing.T, api *apiwrite.Service, engine, uuid, body string, deploy bool, status int, message string) string {
	t.Helper()
	actor := access.Principal{TeamID: 1, UserID: 1, Admin: true}
	if deploy {
		var err error
		actor, err = access.ForSession(t.Context(), api.DB, 1, 1, "owner", nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	method, path, handler := "PATCH", uuid, apiwrite.Handler(Update)
	if uuid == "" {
		method, path, handler = "POST", engine, Create(engine)
		body = `{"project_uuid":"project","environment_uuid":"env","server_uuid":"server",` + body[1:]
	}
	req := httptest.NewRequest(method, "/api/v1/databases/"+path, strings.NewReader(body))
	req.SetPathValue("uuid", uuid)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.Handle(handler)(w, req, actor)
	if w.Code != status || !strings.Contains(w.Body.String(), message) {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var result struct{ UUID string }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if status == 201 && result.UUID == "" {
		t.Fatal("missing uuid")
	}
	return result.UUID
}

func TestCreatePublicDatabase(t *testing.T) {
	api := databaseAPI(t)
	for _, body := range []string{`{"public_port":0}`, `{"public_port":65536}`, `{"is_public":true,"public_port":"abc"}`, `{"public_port":1.5}`, `{"limits_memory":"lots"}`, `{"limits_memory_swappiness":101}`, `{"limits_cpu_shares":-1}`} {
		requestDatabase(t, api, "postgresql", "", body, false, 422, "Validation failed.")
	}
	uuid := requestDatabase(t, api, "postgresql", "", `{"is_public":true,"public_port":1,"limits_memory":1024,"limits_memory_swap":-1,"limits_cpus":0.5}`, false, 201, "")
	var port int
	if err := api.DB.QueryRowContext(t.Context(), "SELECT public_port FROM standalone_postgresqls WHERE is_public AND uuid=$1", uuid).Scan(&port); err != nil || port != 1 {
		t.Fatalf("port %d: %v", port, err)
	}
	requestDatabase(t, api, "postgresql", "", `{"is_public":true,"public_port":1}`, false, 400, "Public port already used by another database.")
}

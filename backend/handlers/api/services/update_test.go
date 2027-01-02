package services

import (
	"encoding/base64"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

const originalCompose = "services:\n  web:\n    image: nginx:alpine\n"

func serviceAPI(t *testing.T, version string) *apiwrite.Service {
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
	if _, err := db.ExecContext(t.Context(), "INSERT INTO services (uuid,name,environment_id,server_id,destination_id,destination_type,compose_parsing_version,docker_compose_raw) VALUES ('svc','original',1,1,1,'App\\Models\\StandaloneDocker',$1,$2)", version, originalCompose); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close() // A failed cache flush must not require a Redis server.
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
}

func patchService(api *apiwrite.Service, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PATCH", "/api/v1/services/svc", strings.NewReader(body))
	req.SetPathValue("uuid", "svc")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.Handle(Update)(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
	return w
}

func TestRejectedURLKeepsServiceName(t *testing.T) {
	api := serviceAPI(t, "4")
	w := patchService(api, `{"name":"new-name","urls":[{"name":"missing","url":"https://probe.invalid"}]}`)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Service container with 'missing' not found.") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var name string
	if err := api.DB.QueryRowContext(t.Context(), "SELECT name FROM services WHERE uuid='svc'").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "original" {
		t.Fatalf("name after rejected update: %q", name)
	}
}

func TestLegacyServiceURLUpdate(t *testing.T) {
	const changed = "services:\n  web:\n    image: nginx:stable\n"
	for _, tc := range []struct {
		name, urls string
		status     int
		message    string
	}{
		{"missing", `[{"name":"web","url":"https://ok.invalid"},{"name":"missing","url":"https://probe.invalid"}]`, 422, "Service container with 'missing' not found."},
		{"conflict", `[{"name":"web","url":"https://taken.invalid"}]`, 409, "Domain conflicts detected."},
		{"accepted", `[{"name":"web","url":"https://ok.invalid"}]`, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := serviceAPI(t, "2")
			write := composestore.WriteLegacyFiles
			t.Cleanup(func() { composestore.WriteLegacyFiles = write })
			var files []string
			composestore.WriteLegacyFiles = func(_ *apiwrite.Unit, service *apiwrite.Record) (any, error) {
				files = append(files, service.Text("docker_compose_raw"))
				return nil, nil
			}
			w := patchService(api, `{"docker_compose_raw":"`+base64.StdEncoding.EncodeToString([]byte(changed))+`","urls":`+tc.urls+`}`)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			var raw string
			if err := api.DB.QueryRowContext(t.Context(), "SELECT docker_compose_raw FROM services WHERE uuid='svc'").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if tc.status == 200 {
				if raw != changed || len(files) != 1 || files[0] != changed {
					t.Fatalf("accepted update: stored %q, writes %q", raw, files)
				}
			} else if raw != originalCompose || len(files) != 0 {
				t.Fatalf("rejected update: stored %q, writes %q", raw, files)
			}
		})
	}
}

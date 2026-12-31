package services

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
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func TestRejectedURLKeepsServiceName(t *testing.T) {
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"INSERT INTO users (id,email) VALUES (1,'owner@example.com')",
		"INSERT INTO instance_settings (id) VALUES (0)",
		"INSERT INTO teams (id,name) VALUES (1,'team')",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)",
		"INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id) VALUES (1,'server','server','192.0.2.1',1,1)",
		"INSERT INTO server_settings (server_id) VALUES (1)",
		"INSERT INTO standalone_dockers (id,name,uuid,network,server_id) VALUES (1,'docker','docker','coolify',1)",
		"INSERT INTO services (uuid,name,environment_id,server_id,destination_id,destination_type,compose_parsing_version,docker_compose_raw) VALUES ('svc','original',1,1,1,'App\\Models\\StandaloneDocker','4','services:\n  web:\n    image: nginx:alpine\n')",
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
	api := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
	req := httptest.NewRequest("PATCH", "/api/v1/services/svc", strings.NewReader(`{"name":"new-name","urls":[{"name":"missing","url":"https://probe.invalid"}]}`))
	req.SetPathValue("uuid", "svc")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.Handle(Update)(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Service container with 'missing' not found.") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var name string
	if err := db.QueryRowContext(t.Context(), "SELECT name FROM services WHERE uuid='svc'").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "original" {
		t.Fatalf("name after rejected update: %q", name)
	}
}

package secrets_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	apisecrets "app/handlers/api/secrets"
	"app/internal/access"
	"app/internal/api"
	"app/internal/scopes"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// The link table cannot enforce the team of a polymorphic resource. An
// inconsistent foreign key must not expose another team's source settings.
func TestManagerSkipsLinksOutsideTheResourceTeam(t *testing.T) {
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
      CREATE TEMP TABLE projects(id bigint,team_id bigint,uuid text);
      CREATE TEMP TABLE environments(id bigint,project_id bigint,uuid text);
      CREATE TEMP TABLE applications(id bigint,environment_id bigint,uuid text,deleted_at timestamp);
      CREATE TEMP TABLE integration_tokens(id bigint,team_id bigint,uuid text,name text,provider text,capabilities json);
      CREATE TEMP TABLE secret_manager_links(resourceable_type text,resourceable_id bigint,integration_token_id bigint,name text,settings json);
      INSERT INTO projects VALUES (1,0,'p');
      INSERT INTO environments VALUES (1,1,'env');
      INSERT INTO applications VALUES (1,1,'app',NULL);
      INSERT INTO integration_tokens VALUES (1,0,'mine','Allowed','vault','["secrets"]'), (2,1,'other','Foreign','vault','["secrets"]');
      INSERT INTO secret_manager_links VALUES ('App\Models\Application',1,1,'shared',NULL), ('App\Models\Application',1,2,'default','{"path":"foreign"}');
    `); err != nil {
		t.Fatal(err)
	}
	p := access.Principal{TeamID: 0, Layers: [][]scopes.Location{{{Project: "p", Environment: "env", Resource: "app"}}}}
	r := httptest.NewRequest("GET", "/api/v1/applications/app/secret-manager", nil)
	r.SetPathValue("uuid", "app")
	w := httptest.NewRecorder()
	apisecrets.Application(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: p})
	var data struct {
		Linked    bool
		Settings  any
		Sources   []struct{ Name string }
		Available []struct{ UUID string } `json:"available_tokens"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Linked || data.Settings != nil || len(data.Sources) != 1 || data.Sources[0].Name != "shared" || len(data.Available) != 1 || data.Available[0].UUID != "mine" {
		t.Fatal("expected only the source and option from the resource team")
	}
	p.Layers[0][0].Resource = "another"
	w = httptest.NewRecorder()
	apisecrets.Application(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: p})
	if w.Code != 404 {
		t.Fatal("ungranted application was visible")
	}
}

package projects_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"app/handlers/api/projects"
	"app/internal/access"
	"app/internal/api"
	"app/internal/scopes"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestProjectReads(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires TEST_DATABASE_URL (PostgreSQL)")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
        CREATE TEMP TABLE projects (id bigint, uuid text, team_id bigint, name text, description text, created_at timestamp, updated_at timestamp, icon_path text, icon_storage_type text, icon_s3_storage_id bigint, canvas_position json);
        CREATE TEMP TABLE environments (id bigint, uuid text, project_id bigint, name text, description text, created_at timestamp, updated_at timestamp, canvas_positions json);
        CREATE TEMP TABLE applications (environment_id bigint, uuid text, deleted_at timestamp);
        CREATE TEMP TABLE services (LIKE applications);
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
        CREATE TEMP TABLE node_workloads (LIKE applications, node_stack_id bigint, preview_of_id bigint, database_type text);
        CREATE TEMP TABLE node_stacks (LIKE applications);
        INSERT INTO projects (id, uuid, team_id, name, created_at, canvas_position) VALUES
          (1, 'other', 20, 'Other', NULL, NULL),
          (2, 'private', 0, 'Private', NULL, NULL),
          (3, 'mine', 0, 'Mine', '2026-03-01 01:02:03', '{"x":0,"y":1}');
        INSERT INTO environments (id, uuid, project_id, name) VALUES
          (1, 'other-env', 1, 'Other'), (2, 'dev', 3, 'Development'), (3, 'prod', 3, 'Production');
        INSERT INTO applications VALUES (3,'app',NULL), (2,'deleted','2026-03-02'), (1,'other-app',NULL);
    `); err != nil {
		t.Fatal(err)
	}

	for _, uuid := range []string{"deleted", "other-app"} {
		if _, err := scopes.Resolve(t.Context(), db, 0, "resource", uuid); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("unexpected result for %q: %v", uuid, err)
		}
	}
	child, err := scopes.Resolve(t.Context(), db, 0, "resource", "app")
	if err != nil {
		t.Fatal(err)
	}
	member := []scopes.Location{{Project: "mine"}, {Project: "private"}}
	token := []scopes.Location{child}
	limited := [][]scopes.Location{member, token}
	const notFound = `{"message":"Project not found."}`
	const mine = `{"id":3,"uuid":"mine","name":"Mine","description":null}`
	for _, tc := range []struct {
		name, uuid string
		layers     [][]scopes.Location
		status     int
		want       string
	}{
		{"unrestricted root team", "", nil, 200, `[{"id":2,"uuid":"private","name":"Private","description":null},` + mine + `]`},
		{"team isolation", "other", nil, 404, notFound},
		{"unknown", "unknown", nil, 404, notFound},
		{"intersect grants", "", limited, 200, `[` + mine + `]`},
		{"denied by member", "", [][]scopes.Location{{{Project: "private"}}, token}, 200, `[]`},
		{"denied by token", "private", limited, 404, notFound},
		{"empty layer denies", "", [][]scopes.Location{{}}, 200, `[]`},
		{"resource shows only its parents", "mine", limited, 200, `{
            "id":3,"uuid":"mine","name":"Mine","description":null,"team_id":0,
            "created_at":"2026-03-01T01:02:03.000000Z","updated_at":null,
            "icon_path":null,"icon_storage_type":null,"icon_s3_storage_id":null,"canvas_position":{"x":0,"y":1},
            "environments":[{"id":3,"uuid":"prod","name":"Production","project_id":3,"description":null,
            "created_at":null,"updated_at":null,"canvas_positions":null}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/api/v1/projects"
			if tc.uuid != "" {
				path += "/" + tc.uuid
			}
			r := httptest.NewRequest("GET", path, nil)
			w := httptest.NewRecorder()
			c := &api.Context{App: &api.App{DB: db}, W: w, R: r, P: access.Principal{TeamID: 0, Layers: tc.layers}}
			if tc.uuid == "" {
				projects.Index(c)
			} else {
				r.SetPathValue("uuid", tc.uuid)
				projects.Show(c)
			}
			var got, want any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.status || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %d %s, expected %d %s", w.Code, w.Body, tc.status, tc.want)
			}
		})
	}
}

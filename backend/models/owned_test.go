package models_test

import (
	"database/sql"
	"os"
	"testing"

	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/models"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestOwnedReadsStayInTheTeam(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	pool, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1) // The temporary tables belong to one connection.
	if _, err := db.ExecContext(t.Context(), `
CREATE TEMP TABLE projects (id bigint, team_id bigint);
CREATE TEMP TABLE environments (id bigint, project_id bigint);
CREATE TEMP TABLE applications (id bigint, uuid text, environment_id bigint, deleted_at timestamp);
CREATE TEMP TABLE application_deployment_queues (id bigint, deployment_uuid text, application_id text);
INSERT INTO projects VALUES (1,0),(2,7);
INSERT INTO environments VALUES (10,1),(20,2);
INSERT INTO applications VALUES (100,'root-app',10,NULL),(200,'other-app',20,NULL),(101,'trashed-app',10,now());
INSERT INTO application_deployment_queues VALUES (1,'root','100'),(2,'other','200'),(3,'trashed','101')`); err != nil {
		t.Fatal(err)
	}
	ctx := apiwrite.WithReads(t.Context(), db)
	const rootTeam = 0
	for uuid, want := range map[string]bool{"root": true, "trashed": true, "other": false} {
		found, err := models.FirstOwned[models.ApplicationDeploymentQueue](ctx, rootTeam, "", "deployment_uuid=$2", uuid)
		if err != nil {
			t.Fatal(err)
		}
		if (found != nil) != want {
			t.Errorf("the root team finds the deployment %q: %t, want %t", uuid, found != nil, want)
		}
	}
	// An OR in the condition must not leave the team.
	apps, err := models.ListOwned[models.Application](ctx, rootTeam, "id", "uuid=$2 OR uuid=$3", "root-app", "other-app")
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].UUID != "root-app" {
		t.Errorf("the root team lists %d applications, want only root-app", len(apps))
	}
}

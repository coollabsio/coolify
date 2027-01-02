package teams

import (
	"path/filepath"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/sqltext"
)

func TestDeletedTeamKeepsNoMembership(t *testing.T) {
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "teams.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []sqltext.SQL{
		"INSERT INTO instance_settings (id) VALUES (0)",
		"INSERT INTO teams (id,name) VALUES (1,'personal'),(2,'deleted')",
		"INSERT INTO users (id,name,email,password) VALUES (1,'owner','owner@example.com','x'),(2,'member','member@example.com','x')",
		"INSERT INTO team_user (team_id,user_id,role) VALUES (1,1,'owner'),(2,1,'owner'),(2,2,'member')",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	service := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	if err := service.InTx(t.Context(), func(u *apiwrite.Unit) error { return DeleteEmptyTeam(u, 2, 1) }); err != nil {
		t.Fatal(err)
	}
	var left, deleted int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM team_user),(SELECT count(*) FROM team_user WHERE team_id=2)").Scan(&left, &deleted); err != nil {
		t.Fatal(err)
	}
	if left != 1 || deleted != 0 {
		t.Errorf("%d memberships, %d of the deleted team", left, deleted)
	}
}

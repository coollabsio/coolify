package identity_test

import (
	"path/filepath"
	"slices"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/identity"
	"app/internal/schema"
	"app/internal/sqltext"
)

func TestRemoveAccessChangesOnlyThePersonalTeamOfTheAccount(t *testing.T) {
	ctx, address := t.Context(), "sqlite:"+filepath.Join(t.TempDir(), "handover.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(ctx, address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	const alice, bob, second = 1, 2, 3
	for _, query := range []sqltext.SQL{
		`INSERT INTO users(id,name,email) VALUES (1,'Alice','alice@example.com'),(2,'Bob','bob@example.com'),(3,'Second','second@example.com')`,
		`INSERT INTO teams(id,name,personal_team) VALUES (10,'Alice Team',true),(20,'Bob Team',true)`,
		// The membership of user 99 is left from a deleted account.
		`INSERT INTO team_user(id,team_id,user_id,role) VALUES (1,20,99,'owner'),(2,10,1,'owner'),(3,20,2,'owner'),(4,10,2,'owner'),(5,20,3,'owner')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}

	write := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	if err := write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := identity.RemoveAccess(u, bob, "test", "2026-01-01 00:00:00")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for team, want := range map[int64][]int64{10: {alice, bob}, 20: {bob}} {
		got, err := apiwrite.Column[int64](ctx, db, `SELECT user_id FROM team_user WHERE team_id=$1 ORDER BY user_id`, team)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("team %d has the members %v, want %v", team, got, want)
		}
	}
}

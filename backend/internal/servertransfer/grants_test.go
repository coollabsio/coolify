package servertransfer

import (
	"path/filepath"
	"testing"

	"go.laravel.com/crypt"

	"app/internal/apiwrite"
	"app/internal/database"
)

func TestImportSkipsRevokedSource(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "transfer.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE projects(id INTEGER,team_id INTEGER);
 CREATE TABLE environments(id INTEGER,uuid TEXT,project_id INTEGER);
 INSERT INTO projects VALUES(1,7),(2,8);
 INSERT INTO environments VALUES(1,'production',1),(2,'created',1),(3,'foreign',2);
 CREATE TABLE integration_tokens(id INTEGER PRIMARY KEY,uuid TEXT,team_id INTEGER,restrict_to_environments BOOLEAN,provider TEXT,name TEXT,token TEXT,capabilities TEXT,metadata TEXT,created_at TIMESTAMP,updated_at TIMESTAMP);
 CREATE TABLE environment_integration_token(integration_token_id INTEGER,environment_id INTEGER,PRIMARY KEY(integration_token_id,environment_id));
 CREATE TABLE secret_manager_links(id INTEGER PRIMARY KEY,uuid TEXT,resourceable_type TEXT,resourceable_id INTEGER,name TEXT,integration_token_id INTEGER,settings TEXT,created_at TIMESTAMP,updated_at TIMESTAMP);
 INSERT INTO integration_tokens(id,uuid,team_id,restrict_to_environments) VALUES(1,'token',7,true);`); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New("base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := (&apiwrite.Service{DB: db, Crypt: key}).Joined(t.Context(), db)
	i := importer{Unit: u, Options: Options{Team: 7, Preserve: true}, made: map[string]map[string]*apiwrite.Record{}}
	token := i.integrationToken(apiwrite.M("uuid", "token", "environment_uuids", []any{"production", "new"}))
	i.remember("integration_token", "token", token)
	i.existingEnvironments = map[int64]bool{1: true}
	fresh := i.integrationToken(apiwrite.M("uuid", "fresh", "restrict_to_environments", true, "environment_uuids", []any{"production", "unmapped"}))
	legacy := i.integrationToken(apiwrite.M("uuid", "legacy"))
	i.restoreGrants("production", 1)
	i.restoreGrants("new", 2)
	i.restoreGrants("new", 2)
	i.restoreGrants("new", 3)
	e := exporter{Unit: u, team: 7}
	restricted, envs := e.environmentAccess(token.ID())
	if !restricted || len(envs) != 1 || envs[0] != "created" {
		t.Fatalf("exported access: %t %v", restricted, envs)
	}
	if restricted, envs := e.environmentAccess(fresh.ID()); !restricted || len(envs) != 1 || envs[0] != "production" {
		t.Fatalf("new token access: %t %v", restricted, envs)
	}
	if restricted, envs := e.environmentAccess(legacy.ID()); restricted || len(envs) != 0 {
		t.Fatalf("legacy token access: %t %v", restricted, envs)
	}
	app := u.New("application")
	if err := app.Fill(apiwrite.M("id", 1, "environment_id", 1)); err != nil {
		t.Fatal(err)
	}
	payload := apiwrite.M("secret_manager_link", apiwrite.M("integration_token_uuid", "token"))
	i.secretLinks(payload, app, "Application Orders")
	if len(i.warnings) != 1 || i.warnings[0] != "Application Orders: a secret manager token is unavailable in the destination environment." {
		t.Errorf("unexpected warnings %v", i.warnings)
	}
	if ok, err := u.Exists("secret_manager_links"); err != nil || ok {
		t.Fatalf("unavailable source imported: %v", err)
	}

	if err := app.Set("environment_id", 2); err != nil {
		t.Fatal(err)
	}
	i.secretLinks(payload, app, "Application Orders")
	if ok, err := u.Exists("secret_manager_links WHERE integration_token_id=1 AND resourceable_id=1"); err != nil || !ok {
		t.Fatalf("granted link missing: %v", err)
	}
}

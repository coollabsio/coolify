package projectconfig

import (
	"path/filepath"
	"slices"
	"testing"

	"app/database/migrations"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/models"
)

func TestComposeDomainChecks(t *testing.T) {
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO instance_settings (id) VALUES (0)"); err != nil {
		t.Fatal(err)
	}
	u := &apiwrite.Unit{Ctx: apiwrite.WithReads(t.Context(), db)}
	ctx := &Context{Call: &apiwrite.Call{Unit: u}}
	const first = "https://web.example.com"
	for _, last := range []string{"https://api.example.com:8080/path/*", "invalid"} {
		var got, want Problems
		v := checker{Context: ctx, base: "resources.api", errs: &got}
		v.Entry = apiwrite.M(
			"build", apiwrite.M("pack", "dockercompose"),
			"compose", apiwrite.M("domains", apiwrite.M("web", apiwrite.M("domain", first+","+last))),
		)
		if err := v.application(); err != nil {
			t.Fatal(err)
		}
		v.base = "resources.stack"
		v.Entry = apiwrite.M(
			"compose", "services:\n  web:\n    image: nginx:alpine\n",
			"services", apiwrite.M("web", apiwrite.M("domains", []any{first, last})),
		)
		if err := v.service(); err != nil {
			t.Fatal(err)
		}
		if last == "invalid" {
			want = Problems{
				{"resources.api.compose.domains.web.domain", "Invalid URL: invalid"},
				{"resources.stack.services.web.domains", "Invalid URL: invalid"},
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", last, got, want)
		}
	}
}

func TestRestrictedSourceCheckedBeforeReplacingLinks(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "config.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`
 CREATE TABLE integration_tokens(id INTEGER PRIMARY KEY,team_id INTEGER,name TEXT,restrict_to_environments BOOLEAN);
 CREATE TABLE environment_integration_token(integration_token_id INTEGER,environment_id INTEGER);
 CREATE TABLE secret_manager_links(resourceable_type TEXT,resourceable_id INTEGER,name TEXT);
 INSERT INTO integration_tokens VALUES(1,7,'vault',true);
 INSERT INTO environment_integration_token VALUES(1,9);
 INSERT INTO secret_manager_links VALUES('App\Models\Application',1,'old');`); err != nil {
		t.Fatal(err)
	}
	u, _ := (&apiwrite.Service{DB: db}).Joined(t.Context(), db)
	ctx := &Context{Call: &apiwrite.Call{Unit: u}, Link: &Link{Team: 7, Environment: &models.Environment{ID: 8}}}
	var got Problems
	v := checker{Context: ctx, base: "resources.api", errs: &got}
	desired := apiwrite.M("token", "vault", "settings", "invalid")
	if err := v.source("secret_manager", desired, true, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, Problems{{"resources.api.secret_manager.token", "This token is unavailable in this environment."}}) {
		t.Errorf("unexpected problems %v", got)
	}
	owner := u.New("application")
	if err := owner.Fill(apiwrite.M("id", 1, "environment_id", 9)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DELETE FROM environment_integration_token"); err != nil {
		t.Fatal(err)
	}
	w := writer{Context: ctx}
	if err := w.secretManager(owner, apiwrite.M("token", "vault")); err == nil || err.Error() != "This token is unavailable in this environment." {
		t.Errorf("write error %v", err)
	}
	if ok, err := u.Exists("secret_manager_links WHERE name='old'"); err != nil || !ok {
		t.Fatalf("old source lost: %v", err)
	}
}

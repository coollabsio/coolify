package variables

import (
	"path/filepath"
	"reflect"
	"testing"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/inertia"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webplace"
)

func TestBrowseKeysAfterAccessIsLost(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "web.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`
 CREATE TABLE team_user(id INTEGER,user_id INTEGER,team_id INTEGER,role TEXT,access TEXT);
 INSERT INTO team_user VALUES(1,1,7,'owner',NULL);
 CREATE TABLE integration_tokens(id INTEGER,team_id INTEGER,restrict_to_environments BOOLEAN,provider TEXT,name TEXT,capabilities TEXT);
 CREATE TABLE environment_integration_token(integration_token_id INTEGER,environment_id INTEGER);
 CREATE TABLE secret_manager_links(id INTEGER,resourceable_type TEXT,resourceable_id INTEGER,name TEXT,integration_token_id INTEGER);
 INSERT INTO integration_tokens VALUES(1,7,true,'vault','Private','["secrets"]'),(2,8,false,'vault','Foreign','["secrets"]');
 INSERT INTO environment_integration_token VALUES(1,9);
 INSERT INTO secret_manager_links VALUES(1,'App\Models\Application',1,'default',1),(2,'App\Models\Application',1,'urls',1);`); err != nil {
		t.Fatal(err)
	}
	u, _ := (&apiwrite.Service{DB: db}).Joined(t.Context(), db)
	app := u.New("application")
	if err := app.Fill(apiwrite.M("id", 1, "environment_id", 9)); err != nil {
		t.Fatal(err)
	}
	access, _, err := webauth.MemberAccess(t.Context(), db, 1, 7)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := webauth.ParseTable([]byte(`{"routes":[
 {"name":"security.integration-tokens"},
 {"name":"project.application.secret-manager.token"},
 {"name":"project.application.secret-manager.settings"},
 {"name":"project.application.secret-manager.remove"},
 {"name":"project.application.secret-manager.keys"},
 {"name":"project.application.secret-manager.reference"},
 {"name":"project.application.secret-manager.import"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &webauth.Context{App: &webauth.App{Table: routes}, Team: &webauth.Team{Role: "owner"}}
	page := &resources.Page{Context: ctx, Unit: u, TeamID: 7, Record: app, Access: access, Type: "application", Place: &webplace.Place{Type: "application", Access: access, Resource: app}}
	props, err := secretManagerProps(page)
	if err != nil {
		t.Fatal(err)
	}
	if props.Get("hasTokens") != true || props.Get("link").(inertia.Props).Get("tokenName") != "Private" {
		t.Fatal("granted source unavailable")
	}

	for _, change := range []sqltext.SQL{"DELETE FROM environment_integration_token", "UPDATE secret_manager_links SET integration_token_id=2", "DELETE FROM secret_manager_links"} {
		if _, err := db.Exec(change); err != nil {
			t.Fatal(err)
		}
		if change != "DELETE FROM secret_manager_links" {
			props, err := secretManagerProps(page)
			if err != nil {
				t.Fatal(err)
			}
			if props.Get("hasTokens") != false || !reflect.DeepEqual(props.Get("link"), inertia.P("unavailable", true)) ||
				!reflect.DeepEqual(props.Get("otherSources"), []inertia.Props{inertia.P("name", "urls", "reference", "{{vault.urls.KEY}}", "unavailable", true)}) {
				t.Error("unavailable source details exposed")
			}
			response, err := VaultKeys(page)
			if err != nil {
				t.Fatal(err)
			}
			if response.Status != 429 || string(response.Body) != `{"message":"This secret manager is unavailable in this environment."}` {
				t.Errorf("autocomplete: %d %s", response.Status, response.Body)
			}
		}
		response, err := BrowseKeys(page)
		if err != nil {
			t.Fatal(err)
		}
		if response.Status != 200 || string(response.Body) != `{"unavailable":true,"toasts":[]}` {
			t.Errorf("%s: %d %s", change, response.Status, response.Body)
		}
	}
}

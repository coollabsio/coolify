package cloneresource

import (
	"path/filepath"
	"testing"

	"app/internal/apiwrite"
	"app/internal/database"
)

func TestCloneSkipsRestrictedSourceOutsideGrant(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "clone.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE integration_tokens(id INTEGER,team_id INTEGER,restrict_to_environments BOOLEAN);
 CREATE TABLE environment_integration_token(integration_token_id INTEGER,environment_id INTEGER);
 CREATE TABLE secret_manager_links(id INTEGER PRIMARY KEY,uuid TEXT DEFAULT 'link',resourceable_type TEXT,resourceable_id INTEGER,name TEXT,integration_token_id INTEGER,settings TEXT,created_at TIMESTAMP,updated_at TIMESTAMP);
 INSERT INTO integration_tokens VALUES(1,7,true),(2,7,false),(3,8,false);
 INSERT INTO environment_integration_token VALUES(1,9);
 INSERT INTO secret_manager_links(resourceable_type,resourceable_id,name,integration_token_id) VALUES('App\Models\Application',1,'prod',1),('App\Models\Application',1,'shared',2),('App\Models\Application',1,'foreign',3);`); err != nil {
		t.Fatal(err)
	}
	u, _ := (&apiwrite.Service{DB: db}).Joined(t.Context(), db)
	source := u.New("application")
	if err := source.Fill(apiwrite.M("id", 1, "name", "Orders")); err != nil {
		t.Fatal(err)
	}
	omitted, err := OmittedSources(u, 7, []*apiwrite.Record{source})
	if err != nil || len(omitted) != 1 || omitted[0] != "Orders / prod" {
		t.Fatalf("omitted %v, %v", omitted, err)
	}
	restricted, err := RestrictedSources(u, source, 7)
	if err != nil || len(restricted) != 1 || restricted[0].Name != "prod" || len(restricted[0].Allowed) != 1 || restricted[0].Allowed[0] != 9 {
		t.Fatalf("sources %v, %v", restricted, err)
	}
	for _, env := range []int64{8, 9} {
		names := "foreign"
		if env == 8 {
			names = "prod, foreign"
		}
		if got, err := MoveBlocker(u, source, 7, env); err != nil || got != "These secret manager sources are unavailable in the target environment: "+names+". Remove them, or allow their tokens in that environment." {
			t.Errorf("blocker %q, %v", got, err)
		}
		target := u.New("application")
		if err := target.Fill(apiwrite.M("id", env, "environment_id", env)); err != nil {
			t.Fatal(err)
		}
		c := copier{Unit: u, Request: Request{Team: 7, Source: source}, clone: target}
		if err := c.secretLinks(); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"prod": env == 9, "shared": true, "foreign": false} {
			if ok, err := u.Exists("secret_manager_links WHERE resourceable_id=$1 AND name=$2", env, name); err != nil || ok != want {
				t.Errorf("%s in %d: %t, %v", name, env, ok, err)
			}
		}
	}
}

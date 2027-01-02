package tags

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/scopes"
	"app/internal/sqltext"
)

func tagService(t *testing.T) *apiwrite.Service {
	t.Helper()
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "tags.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		if _, err := db.Exec("CREATE TABLE " + sqltext.Name(apiwrite.ModelOf(kind).Table) + "(id INTEGER, uuid TEXT, environment_id INTEGER, deleted_at TEXT)"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`
 CREATE TABLE projects(id INTEGER,uuid TEXT,team_id INTEGER);
 CREATE TABLE environments(id INTEGER,uuid TEXT,project_id INTEGER);
 CREATE TABLE tags(id INTEGER PRIMARY KEY,uuid TEXT,name TEXT,team_id INTEGER,created_at TIMESTAMP,updated_at TIMESTAMP,UNIQUE(team_id,name));
 CREATE TABLE taggables(tag_id INTEGER,taggable_id INTEGER,taggable_type TEXT, UNIQUE(tag_id,taggable_id,taggable_type));
 INSERT INTO projects VALUES(1,'p',1);
 INSERT INTO environments VALUES(1,'env',1);
 INSERT INTO applications VALUES(1,'target',1,NULL),(2,'private',1,NULL),(3,'deleted',1,'2026-01-01');
 INSERT INTO services VALUES(1,'public',1,NULL);
 INSERT INTO tags(id,name,team_id,uuid) VALUES(1,'visible',1,'v'),(2,'hidden',1,'h'),(3,'deleted',1,'d'),(4,'other',2,'o'),(5,'unused',1,'u'),(6,'old tag',1,'s');
 INSERT INTO taggables VALUES(1,1,'App\Models\Service'),(2,2,'App\Models\Application'),(3,3,'App\Models\Application'),(4,1,'App\Models\Service'),(6,1,'App\Models\Service');
 `); err != nil {
		t.Fatal(err)
	}
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
}

func TestConcurrentTagCreationAndAttachment(t *testing.T) {
	s := tagService(t)
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			done <- s.InTx(t.Context(), func(u *apiwrite.Unit) error {
				r := u.New("application")
				if err := r.Set("id", 1); err != nil {
					return err
				}
				tag, _, err := Create(u, 1, "parallel")
				if err != nil {
					return err
				}
				_, err = Attach(u, r, tag.ID)
				return err
			})
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM tags JOIN taggables ON tags.id=tag_id WHERE name='parallel' AND team_id=1 AND taggable_id=1 AND taggable_type='App\Models\Application'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("want one link, got %d, error %v", count, err)
	}
}

func TestAttachmentVisibility(t *testing.T) {
	s := tagService(t)
	if err := s.InTx(t.Context(), func(u *apiwrite.Unit) error {
		r := u.New("application")
		if err := r.Set("id", 1); err != nil {
			return err
		}
		target := &apiwrite.Resource{Record: r}
		c := &apiwrite.Call{Unit: u, P: access.Principal{TeamID: 1, Layers: [][]scopes.Location{
			{{Project: "p", Environment: "env"}},
			{{Project: "p", Environment: "env", Resource: "public"}, {Project: "p", Environment: "env", Resource: "target"}, {Project: "p", Environment: "env", Resource: "deleted"}},
		}}}
		for _, name := range []string{"hidden", "unused", "deleted", "other", "missing", "two words", strings.Repeat("x", 256), "visible"} {
			want := 403
			switch name {
			case "two words", strings.Repeat("x", 256):
				want = 422
			case "visible":
				want = 0
			}
			check := func(stage string, err error) {
				t.Helper()
				got := 0
				if err != nil {
					if resp, ok := apiwrite.Failure(err); ok {
						got = resp.Status
					} else {
						t.Fatal(err)
					}
				}
				if got != want {
					t.Errorf("%s %.12s: status %d, want %d", stage, name, got, want)
				}
			}
			_, err := Names(c, apiwrite.Input{Map: apiwrite.M("tags", []any{name})})
			check("create", err)
			check("attach", AttachNames(c, target, []string{name}))
		}
		if err := AttachNames(c, target, []string{"visible"}); err != nil {
			return err
		}
		var count, id int
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT count(*),coalesce(max(tag_id),0) FROM taggables WHERE taggable_type='App\Models\Application' AND taggable_id=1`).Scan(&count, &id); err != nil {
			return err
		}
		if count != 1 || id != 1 {
			return fmt.Errorf("expected only visible tag once, got %d links, max ID %d", count, id)
		}
		if err := AttachNames(c, target, []string{"old tag"}); err != nil {
			t.Errorf("existing tag with a space: %v", err)
		}
		c.P.Layers = [][]scopes.Location{nil}
		if err := AttachNames(c, target, []string{"visible"}); err == nil {
			t.Fatal("empty grant layer allowed a tag")
		}
		c.P.Layers = nil
		if err := AttachNames(c, target, []string{"unused"}); err != nil {
			return err
		}
		c.P.Admin = true
		if err := AttachNames(c, target, []string{"old tag", "new"}); err != nil {
			return err
		}
		var linked string
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT name FROM tags JOIN taggables ON tag_id=tags.id WHERE name='new' AND team_id=1 AND taggable_id=1 AND taggable_type='App\Models\Application'`).Scan(&linked); err != nil {
			return err
		}
		tag, created, err := Create(u, 1, "visible")
		if err != nil {
			return err
		}
		if created || tag.ID != 1 {
			t.Fatal("duplicate creation did not return the existing tag")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidTagName(t *testing.T) {
	for raw, valid := range map[string]bool{"  <b>Ops</b>  ": true, "two words": false, "two\twords": false, "two\u00a0words": false, "x": false} {
		if got := InvalidName(Sanitize(raw)) == ""; got != valid {
			t.Errorf("%q: valid %v, want %v", raw, got, valid)
		}
	}
}

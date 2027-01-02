package apiwrite

import (
	"path/filepath"
	"testing"

	"app/internal/access"
	"app/internal/database"
	"app/internal/scopes"
)

func TestManagedResourceDenialRespectsEnvironmentAccess(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "links.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE environment_config_links(id INTEGER, environment_id INTEGER, mode TEXT, file_path TEXT, branch TEXT); INSERT INTO environment_config_links VALUES (1, 2, 'git', 'private/file.json', 'release')"); err != nil {
		t.Fatal(err)
	}
	service := &Service{DB: db, Effects: &access.Effects{Writer: db}}
	if err := service.InTx(t.Context(), func(u *Unit) error {
		r := u.New("application")
		for key, value := range map[string]any{"uuid": "app", "environment_id": 2, "config_key": "app"} {
			if err := r.Set(key, value); err != nil {
				return err
			}
		}
		res := &Resource{Record: r, Project: "proj", Environment: "env"}
		for child, details := range map[string]string{"app": "", "": " (private/file.json on release)"} {
			c := &Call{Unit: u, P: access.Principal{Admin: true, Layers: [][]scopes.Location{{{Project: "proj", Environment: "env", Resource: child}}}}}
			refusal, ok := c.Authorize("update", res).(*failure)
			want := "Managed by coolify.json" + details + ". Change the file, or ask a team admin to suspend the link."
			if !ok || refusal.Status != 403 || refusal.Body.(*Map).Get("message") != want {
				t.Errorf("resource scope %q: %#v", child, refusal)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

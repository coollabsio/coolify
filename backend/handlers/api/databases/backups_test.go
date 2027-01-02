package databases

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/sqltext"
)

func TestBackupStorageBelongsToTokenTeam(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "backups.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []sqltext.SQL{
		"CREATE TABLE s3_storages (uuid text, team_id integer, deleted_at timestamp)",
		"INSERT INTO s3_storages VALUES ('mine',1,NULL),('other',2,NULL)",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	c := &apiwrite.Call{Unit: &apiwrite.Unit{Ctx: apiwrite.WithReads(t.Context(), db)}, P: access.Principal{TeamID: 1}}
	const invalid = "The selected s3 storage uuid is invalid."
	for uuid, want := range map[string]string{"mine": "", "other": invalid, "missing": invalid} {
		in := apiwrite.Input{Map: apiwrite.M("frequency", "daily", "s3_storage_uuid", uuid)}
		if got := validateBackup(c, in, newFrequency).FirstOf("s3_storage_uuid"); got != want {
			t.Errorf("%s: got %q, want %q", uuid, got, want)
		}
	}
}

func TestManagedBackupValidation(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "schedules.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []sqltext.SQL{
		"CREATE TABLE projects(id integer,uuid text,team_id integer)",
		"CREATE TABLE environments(id integer,uuid text,project_id integer)",
		"CREATE TABLE s3_storages(id integer,uuid text,name text,team_id integer,deleted_at timestamp)",
		"CREATE TABLE scheduled_database_backups(id integer,uuid text,database_id integer,database_type text,team_id integer,deleted_at timestamp)",
		`INSERT INTO scheduled_database_backups VALUES(5,'other',1,'App\Models\StandalonePostgresql',1,NULL)`,
		"CREATE TABLE environment_config_links(id integer,environment_id integer,mode text,suspended_at timestamp)",
		"INSERT INTO environment_config_links VALUES(1,1,'api',NULL)",
		"CREATE TABLE standalone_postgresqls(id integer,uuid text,environment_id integer,status text,config_key text,deleted_at timestamp)",
		"INSERT INTO projects VALUES(1,'project',1)",
		"INSERT INTO environments VALUES(1,'env',1)",
		"INSERT INTO standalone_postgresqls VALUES(1,'db',1,'exited','managed',NULL)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	service := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	p, err := access.ForSession(t.Context(), db, 1, 1, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	for method, h := range map[string]apiwrite.Handler{"POST": CreateBackup, "PATCH": UpdateBackup} {
		path := "/api/v1/databases/db/backups"
		if method == "PATCH" {
			path += "/missing"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(`{"frequency":"bad-cron","backup_now":true}`))
		r.SetPathValue("uuid", "db")
		r.SetPathValue("scheduled_backup_uuid", "missing")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		service.Handle(h)(w, r, p)
		if w.Code != 422 || !strings.Contains(w.Body.String(), `"backup_now":["The database must be running to start a backup."]`) {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}

	r := httptest.NewRequest("PATCH", "/api/v1/databases/db/backups/missing", strings.NewReader(`{"scheduled_backup_uuid":"other","s3_storage_uuids":["invalid"]}`))
	r.SetPathValue("uuid", "db")
	r.SetPathValue("scheduled_backup_uuid", "missing")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	service.Handle(UpdateBackup)(w, r, p)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "Backup config not found.") {
		t.Errorf("request replaced route UUID: %d %s", w.Code, w.Body.String())
	}
}

package databases

import (
	"path/filepath"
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

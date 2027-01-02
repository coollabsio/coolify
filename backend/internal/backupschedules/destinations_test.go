package backupschedules

import (
	"path/filepath"
	"testing"

	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/sqltext"
)

func TestRequestedDestinations(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "s3.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []sqltext.SQL{
		"CREATE TABLE s3_storages(id integer,uuid text,name text,team_id integer,is_usable boolean,deleted_at timestamp)",
		"INSERT INTO s3_storages VALUES(1,'old','A',1,false,NULL),(2,'new','B',1,false,NULL),(3,'foreign','C',2,true,NULL),(4,'usable','D',1,true,NULL)",
		"CREATE TABLE scheduled_database_backup_s3_storage(scheduled_database_backup_id integer,s3_storage_id integer)",
		"CREATE TABLE scheduled_volume_backup_s3_storage(scheduled_volume_backup_id integer,s3_storage_id integer)",
		"INSERT INTO scheduled_volume_backup_s3_storage VALUES(5,1)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	u := &apiwrite.Unit{Ctx: apiwrite.WithReads(t.Context(), db)}
	primary := int64(1)
	for kind, msg := range map[string]string{"scheduled_database_backup": "The selected S3 storage is invalid for this team.", "scheduled_volume_backup": UnusableStorage} {
		d := Destinations{Kind: kind, ID: 5}
		if kind == "scheduled_database_backup" {
			d.Primary = &primary
		}
		for uuid, allowed := range map[string]bool{"old": true, "new": false, "foreign": false, "usable": true} {
			in := apiwrite.Input{Map: apiwrite.M("s3_storage_uuids", []any{uuid})}
			list, _, err := d.Requested(u, 1, in, msg)
			if allowed {
				if err != nil || len(list) != 1 || list[0].UUID != uuid {
					t.Errorf("%s %s: %v, %v", kind, uuid, StorageIDs(list), err)
				}
			} else if err != (InvalidField{"s3_storage_uuids", msg}) {
				t.Errorf("%s %s: %v", kind, uuid, err)
			}
		}
	}
}

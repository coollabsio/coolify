package databases

import (
	"slices"
	"strings"
	"testing"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webplace"
)

func TestDatabaseProxyChanges(t *testing.T) {
	api := databaseAPI(t)
	uuid := requestDatabase(t, api, "postgresql", "", `{"public_port":65535}`, false, 201, "")
	patch := func(body string, deploy bool, status int, message string) {
		t.Helper()
		requestDatabase(t, api, "", uuid, body, deploy, status, message)
	}
	patch(`{"is_public":true}`, false, 403, "Making a database public or private")
	patch(`{"is_public":true}`, true, 422, "Database must be started to be publicly accessible.")
	patch(`{"limits_memory_reservation":"lots"}`, false, 422, "limits_memory_reservation")
	patch(`{"public_port":1.5}`, false, 422, "public_port")
	setStatus := func(status string) {
		if _, err := api.DB.Exec("UPDATE standalone_postgresqls SET status=$1 WHERE uuid=$2", status, uuid); err != nil {
			t.Fatal(err)
		}
	}
	setStatus("running:healthy")
	patch(`{"is_public":true}`, true, 200, "Database updated.")
	patch(`{"public_port":80}`, true, 200, "Database updated.")
	setStatus("exited")
	patch(`{"public_port_timeout":42}`, false, 403, "Changing the public port or timeout")
	patch(`{"public_port_timeout":42}`, true, 200, "Database updated.")
	patch(`{"public_port":1}`, true, 200, "Database updated.")
	patch(`{"is_public":false}`, true, 200, "Database updated.")
	const start = `App\Actions\Database\StartDatabaseProxy`
	if got := *api.Queue.(*databaseJobs); !slices.Equal(got, []string{start, start, `App\Actions\Database\StopDatabaseProxy`}) {
		t.Fatalf("jobs %v", got)
	}
}

func TestDatabasePasswords(t *testing.T) {
	api := databaseAPI(t)
	for _, engine := range []string{"clickhouse", "influxdb", "keydb", "dragonfly"} {
		t.Run(engine, func(t *testing.T) {
			field := engine + "_password"
			locked := engine == "clickhouse" || engine == "influxdb"
			if locked {
				field = engine + "_admin_password"
			}
			original := `{"` + field + `":"OriginalPassword123"}`
			uuid := requestDatabase(t, api, engine, "", original, false, 201, "")
			if _, err := api.DB.Exec("UPDATE "+sqltext.Name(apiwrite.ModelOf("standalone_"+engine).Table)+" SET started_at=CURRENT_TIMESTAMP WHERE uuid=$1", uuid); err != nil {
				t.Fatal(err)
			}
			requestDatabase(t, api, "", uuid, original, false, 200, "Database updated.")
			change := `{"` + field + `":"ChangedPassword123"}`
			if locked {
				requestDatabase(t, api, "", uuid, change, false, 422, "This value can only be changed before the first start.")
				return
			}
			if engine == "keydb" {
				requestDatabase(t, api, "", uuid, `{"keydb_conf":"cmVxdWlyZXBhc3MgYWJj","keydb_password":"ChangedPassword123"}`, false, 422, "The requirepass directive")
			}
			setVariable := func(value string) {
				t.Helper()
				err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
					db, err := u.Load("standalone_"+engine, "uuid=$1", uuid)
					if err != nil {
						return err
					}
					owner, err := envvars.OwnerOf(u, db)
					if err != nil {
						return err
					}
					_, err = owner.UpdateOrCreate("REDIS_PASSWORD", false, apiwrite.M("value", value))
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			setVariable("from-variable")
			requestDatabase(t, api, "", uuid, change, false, 422, "The REDIS_PASSWORD environment variable sets the password. Change it there.")
			requestDatabase(t, api, "", uuid, original, false, 200, "Database updated.")
			setVariable("")
			requestDatabase(t, api, "", uuid, change, false, 200, "Database updated.")
		})
	}
}

func TestGeneralChangesKeyDBPasswordAfterStart(t *testing.T) {
	api := databaseAPI(t)
	uuid := requestDatabase(t, api, "keydb", "", `{"keydb_password":"OriginalPassword123"}`, false, 201, "")
	if _, err := api.DB.Exec("INSERT INTO team_user (user_id,team_id,role) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.DB.Exec("UPDATE standalone_keydbs SET started_at=CURRENT_TIMESTAMP WHERE uuid=$1", uuid); err != nil {
		t.Fatal(err)
	}
	user, err := webauth.LoadUser(t.Context(), api.DB, "id=$1", 1)
	if err != nil {
		t.Fatal(err)
	}
	save := func(conf, want, message string) {
		t.Helper()
		err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
			c := &webauth.Context{Context: t.Context(), App: &webauth.App{DB: api.DB}, User: user, Input: map[string]any{"keydbPassword": "ChangedPassword123", "keydbConf": conf}}
			place, err := webplace.FromUUID(c, u, "database", uuid)
			if err != nil {
				return err
			}
			page := resources.Of(c, place)
			reply, err := resources.SaveDatabase(page)
			if err != nil {
				return err
			}
			if reply.Status != 200 || !strings.Contains(string(reply.Body), message) {
				t.Errorf("want %q in General response", message)
			}
			if err := u.Refresh(page.Record); err != nil {
				return err
			}
			if page.Record.Text("keydb_password") != want {
				t.Error("wrong stored password")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	save("requirepass config", "OriginalPassword123", "The requirepass directive")
	save("# requirepass config", "ChangedPassword123", "Database updated.")
}

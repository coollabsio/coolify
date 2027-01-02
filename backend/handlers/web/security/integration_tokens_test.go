package security

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/handlers/api/credentials"
	"app/internal/access"
	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/integrationtokens"
	"app/internal/outbound"
	"app/internal/schema"
	"app/internal/sqltext"
	"app/models"
	"go.laravel.com/crypt"
)

func TestIntegrationEnvironmentAccess(t *testing.T) {
	duringCheck := make(chan func(), 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case change := <-duringCheck:
			change()
		default:
		}
		w.WriteHeader(200)
	}))
	defer provider.Close()
	t.Setenv("APP_ENV", "testing")
	t.Setenv("COOLIFY_OUTBOUND_FIXTURE", provider.URL)
	address := "sqlite:" + filepath.Join(t.TempDir(), "tokens.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	exec := func(q sqltext.SQL) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO instance_settings (id) VALUES (0)")
	exec("INSERT INTO users (id,email) VALUES (1,'owner@example.com')")
	exec("INSERT INTO teams (id,name) VALUES (1,'team'),(2,'other')")
	exec("INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','Shop',1),(2,'other','Other',2)")
	exec("INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'prod','Production',1),(2,'dev','Dev',1),(3,'foreign','Other',2)")
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	svc := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}, Crypt: key, HTTP: outbound.New(db, false), Debug: true}
	actor := access.Principal{TeamID: 1, UserID: 1, Admin: true}
	var uuid string
	write := func(body string, status int) map[string]json.RawMessage {
		t.Helper()
		method, handler := "PATCH", credentials.UpdateIntegration
		if uuid == "" {
			method, handler = "POST", credentials.CreateIntegration
		}
		req := httptest.NewRequest(method, "/api/v1/security/integration-tokens/"+uuid, strings.NewReader(body))
		req.SetPathValue("uuid", uuid)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		svc.Handle(handler)(w, req, actor)
		var result map[string]json.RawMessage
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("expected %d, got %d %s", status, w.Code, w.Body.String())
		}
		return result
	}
	write(`{"name":"DNS","provider":"cloudflare","token":"fake","environment_uuids":null}`, 422)
	write(`{"name":"Invalid","provider":"doppler","token":"dp.st.test","environment_uuids":["foreign"]}`, 422)
	created := write(`{"name":"Orders","provider":"doppler","token":"dp.st.test","environment_uuids":["prod"]}`, 201)
	if err := json.Unmarshal(created["uuid"], &uuid); err != nil {
		t.Fatal(err)
	}
	check := func(expected string) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/security/integration-tokens", nil)
		credentials.ListIntegrations(&api.Context{App: &api.App{DB: db}, W: w, R: req, P: actor})
		var result []map[string]json.RawMessage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result) != 1 || string(result[0]["environment_uuids"]) != expected || result[0]["token"] != nil {
			t.Fatalf("expected %s, got %d %s", expected, w.Code, w.Body.String())
		}
	}
	check(`["prod"]`)
	exec(`INSERT INTO applications (id,uuid,name,git_repository,git_branch,build_pack,environment_id)
 VALUES (1,'orders','Orders','repo','main','dockerfile',1),(2,'preview','Preview','repo','main','dockerfile',2)`)
	exec(`INSERT INTO secret_manager_links (uuid,resourceable_type,resourceable_id,integration_token_id,name)
 VALUES ('a','App\Models\Application',1,1,'default'),('b','App\Models\Application',1,1,'other'),('c','App\Models\Application',2,1,'default')`)
	if err := svc.InTx(t.Context(), func(u *apiwrite.Unit) error {
		projects, err := environmentProjects(u, 1)
		if err != nil {
			return err
		}
		got, _ := json.Marshal(projects)
		if string(got) != `[{"uuid":"project","name":"Shop","environments":[{"uuid":"prod","name":"Production"},{"uuid":"dev","name":"Dev"}]}]` {
			t.Errorf("picker: %s", got)
		}
		resources, err := resourcesWithAccess(u, 1)
		if err != nil {
			return err
		}
		got, _ = json.Marshal(resources[1])
		if string(got) != `[{"environmentUuid":"prod","label":"Shop / Production / Orders"}]` {
			t.Errorf("linked: %s", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM applications")
	denied := write(`{"environment_uuids":["foreign"]}`, 422)
	if string(denied["errors"]) != `{"environment_uuids":["Select distinct environments belonging to this team."]}` {
		t.Errorf("foreign environment errors: %s", denied["errors"])
	}
	for _, bad := range []string{`["prod","prod"]`, `{"key":"prod"}`, `[1]`} {
		write(`{"environment_uuids":`+bad+`}`, 422)
	}
	write(`{"environment_uuids":["prod","dev"]}`, 200)
	check(`["dev","prod"]`)
	write(`{"environment_uuids":["prod"]}`, 200)
	write(`{"name":"Renamed"}`, 200)
	check(`["prod"]`)
	exec("DELETE FROM environments WHERE id=1")
	check("[]")
	form := func(loaded, selected any, status int, rotate bool) {
		t.Helper()
		req := httptest.NewRequest("POST", "/security/integration-tokens/"+uuid, nil)
		w := httptest.NewRecorder()
		svc.Handle(func(c *apiwrite.Call) (*apiwrite.Response, error) {
			token, err := models.Find[models.IntegrationToken](c.Ctx, 1)
			if err != nil {
				return nil, err
			}
			in := apiwrite.Input{Map: apiwrite.M("name", "Edited", "capabilities", []any{"secrets"}, "loadedEnvironmentAccess", loaded, "environmentAccess", selected)}
			if rotate {
				in.Set("token", "dp.st.rotated")
			}
			if err := integrationtokens.Change(c, token, integrationOf(in, "doppler"), "ui"); err != nil {
				return nil, err
			}
			return apiwrite.Message(200, "saved")
		})(w, req, actor)
		if w.Code != status {
			t.Fatalf("expected %d, got %d %s", status, w.Code, w.Body.String())
		}
	}
	form(nil, nil, 200, false)
	check("[]")
	form(nil, []any{"dev"}, 422, false)
	check("[]")
	form([]any{"prod"}, []any{"dev", "foreign"}, 200, false)
	check(`["dev"]`)
	if got := write(`{"environment_uuids":[]}`, 200); string(got["environment_uuids"]) != "[]" {
		t.Fatal("deny-all missing")
	}
	write(`{"environment_uuids":null}`, 200)
	check("null")
	var audit []byte
	if err := db.QueryRow("SELECT metadata FROM audit_events WHERE event='api.integration_token.updated' ORDER BY id DESC LIMIT 1").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(audit, &fields) != nil || string(fields["previous_environment_uuids"]) != "[]" || string(fields["environment_uuids"]) != `"all"` {
		t.Error("wrong audit for deny-all to unrestricted")
	}

	duringCheck <- func() {
		if _, err := db.Exec("UPDATE integration_tokens SET restrict_to_environments=true WHERE id=1"); err != nil {
			t.Error(err)
		}
	}
	form(nil, []any{"dev"}, 422, true)
	check("[]")
	var secret string
	if err := db.QueryRow("SELECT token FROM integration_tokens WHERE id=1").Scan(&secret); err != nil {
		t.Fatal(err)
	}
	if got, err := key.DecryptString(secret); err != nil || got != "dp.st.test" {
		t.Fatal("stale form rotated the token")
	}
}

func TestAccessFormRequiresBothSelections(t *testing.T) {
	for _, field := range []string{"loadedEnvironmentAccess", "environmentAccess"} {
		in := apiwrite.Input{Map: apiwrite.M("name", "Name", "capabilities", []any{"secrets"}, "environmentAccess", nil, "loadedEnvironmentAccess", nil)}
		in.Delete(field)
		if errs := in.Validate(nil, integrationRules("doppler", true)...); formErrors(errs).Get("environmentAccess") == nil {
			t.Errorf("accepted missing %s", field)
		}
	}
}

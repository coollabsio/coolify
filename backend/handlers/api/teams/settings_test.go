package teams_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"app/handlers/api/teams"
	"app/internal/access"
	"app/internal/api"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.laravel.com/crypt"
)

func TestInstanceMailRequiresRootTeamAdmin(t *testing.T) {
	for _, p := range []access.Principal{{TeamID: 9, Admin: true, Sensitive: true}, {TeamID: 0}} {
		w := httptest.NewRecorder()
		teams.ShowInstanceEmail(&api.Context{App: &api.App{}, W: w, R: httptest.NewRequest("GET", "/api/v1/settings/email", nil), P: p})
		if w.Code != 403 || strings.Contains(w.Body.String(), "smtp") {
			t.Fatal("unexpected access to instance settings")
		}
	}
}

func TestUnreadableCredentialDoesNotExposePartialSettings(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TEMP TABLE instance_settings(
		id bigint, smtp_enabled boolean, smtp_port integer, smtp_encryption text, smtp_timeout integer, smtp_ehlo_domain text,
		resend_enabled boolean, smtp_from_address text, smtp_from_name text, smtp_host text, smtp_username text,
		smtp_password text, resend_api_key text, resend_from_address text, resend_from_name text,
		notification_from_address text, notification_from_name text, extra_private text)`)
	if err != nil {
		t.Fatal(err)
	}
	key := crypt.GenerateKey(crypt.AES256CBC)
	t.Setenv("APP_KEY", key)
	t.Setenv("APP_PREVIOUS_KEYS", "")
	e, err := crypt.New(key, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO pg_temp.instance_settings(id,smtp_enabled,smtp_username,smtp_password,extra_private)
		VALUES (0,true,$1,'invalid-value','private')`, e.EncryptString("example-user"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(sensitive bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		p := access.Principal{TeamID: 0, Admin: true, Sensitive: sensitive}
		teams.ShowInstanceEmail(&api.Context{App: &api.App{DB: db}, W: w, R: httptest.NewRequest("GET", "/api/v1/settings/email", nil), P: p})
		return w
	}
	var fields map[string]any
	public := read(false)
	if public.Code != 200 || json.Unmarshal(public.Body.Bytes(), &fields) != nil || fields["smtp_enabled"] != true || len(fields) != 6 {
		t.Fatal("public settings must be available without any credential fields")
	}
	private := read(true)
	var failure map[string]any
	if private.Code != 503 || json.Unmarshal(private.Body.Bytes(), &failure) != nil || len(failure) != 1 || failure["message"] != "Service unavailable." {
		t.Fatal("unreadable password must fail safely")
	}
}

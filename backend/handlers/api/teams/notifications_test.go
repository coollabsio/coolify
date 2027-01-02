package teams

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func testAPI(t *testing.T) *apiwrite.Service {
	t.Helper()
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []sqltext.SQL{
		"INSERT INTO users (id,email) VALUES (1,'owner@example.com')",
		"INSERT INTO instance_settings (id,fqdn) VALUES (0,'https://taken.invalid')",
		"INSERT INTO teams (id,name) VALUES (1,'team')",
	} {
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close() // A failed cache flush must not require a Redis server.
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
}

func TestChannelUpdates(t *testing.T) {
	api := testAPI(t)
	patch := func(channel, body string, status int, field string) {
		t.Helper()
		req := httptest.NewRequest("PATCH", "/api/v1/notifications/"+channel, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(UpdateChannel(channel))(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
		if w.Code != status || !strings.Contains(w.Body.String(), field) {
			t.Errorf("%s status %d: %s", channel, w.Code, w.Body.String())
		}
	}
	for channel, field := range map[string]string{"discord": "discord_webhook_url", "gotify": "gotify_token", "pushover": "pushover_user_key", "slack": "slack_webhook_url", "webhook": "webhook_url"} {
		patch(channel, `{"`+channel+`_enabled":true}`, 422, field)
	}
	patch("email", `{"smtp_enabled":true}`, 422, "smtp_host")
	patch("email", `{"resend_enabled":true}`, 422, "resend_api_key")
	patch("email", `{"resend_enabled":true,"resend_api_key":"example","resend_from_address":"a@example.com","resend_from_name":"Team"}`, 200, "")
	patch("email", `{"resend_from_name":null}`, 422, "resend_from_name")
	if _, err := api.DB.Exec("UPDATE email_notification_settings SET resend_from_name=NULL"); err != nil {
		t.Fatal(err)
	}
	patch("email", `{"deployment_success_email_notifications":true}`, 200, "")
	patch("ntfy", `{"ntfy_enabled":true}`, 422, "ntfy_topic")
	patch("telegram", `{"telegram_token":"example"}`, 200, "")
	patch("telegram", `{"telegram_enabled":true}`, 422, "telegram_chat_id")
	patch("telegram", `{"telegram_enabled":true,"telegram_chat_id":"123"}`, 200, "")
	patch("telegram", `{"telegram_token":null}`, 422, "The telegram_token field is required when telegram_enabled is true.")
	if _, err := api.DB.Exec("UPDATE telegram_notification_settings SET telegram_chat_id=NULL"); err != nil {
		t.Fatal(err)
	}
	patch("telegram", `{"telegram_token":"replacement"}`, 422, "The telegram_chat_id field is required when telegram_enabled is true.")
	patch("ntfy", `{"ntfy_auth_method":"token","ntfy_username":"unused","ntfy_password":"unused","ntfy_token":"example"}`, 200, "")
	var ok bool
	if err := api.DB.QueryRow("SELECT ntfy_username IS NULL AND ntfy_password IS NULL AND ntfy_token IS NOT NULL FROM ntfy_notification_settings WHERE team_id=1").Scan(&ok); err != nil || !ok {
		t.Errorf("unexpected credentials: %v", err)
	}
	patch("ntfy", `{"ntfy_auth_method":"basic","ntfy_username":"user","ntfy_password":"example"}`, 200, "")
	if err := api.DB.QueryRow("SELECT ntfy_username IS NOT NULL AND ntfy_password IS NOT NULL AND ntfy_token IS NULL FROM ntfy_notification_settings WHERE team_id=1").Scan(&ok); err != nil || !ok {
		t.Errorf("unexpected basic credentials: %v", err)
	}
	patch("ntfy", `{"ntfy_auth_method":"none"}`, 200, "")
	if err := api.DB.QueryRow("SELECT ntfy_username IS NULL AND ntfy_password IS NULL AND ntfy_token IS NULL FROM ntfy_notification_settings WHERE team_id=1").Scan(&ok); err != nil || !ok {
		t.Errorf("unused credentials left: %v", err)
	}
}

func TestEmailProviderChanges(t *testing.T) {
	for _, instance := range []bool{false, true} {
		api := testAPI(t)
		team, handler, table := int64(1), UpdateChannel("email"), "email_notification_settings"
		if instance {
			team, handler, table = 0, UpdateInstanceEmail, "instance_settings"
		}
		patch := func(body string, status int, part string) {
			t.Helper()
			req := httptest.NewRequest("PATCH", "/api/v1/settings/email", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.Handle(handler)(w, req, access.Principal{TeamID: team, UserID: 1, Admin: true})
			if w.Code != status || !strings.Contains(w.Body.String(), part) {
				t.Errorf("%s %d %s", table, w.Code, w.Body.String())
			}
		}
		patch(`{"smtp_enabled":true,"resend_enabled":true}`, 422, `"smtp_enabled":["SMTP and Resend cannot be enabled at the same time."],"resend_enabled":["SMTP and Resend cannot be enabled at the same time."]`)
		if instance {
			patch(`{"smtp_enabled":true}`, 422, "SMTP Host is required.")
			patch(`{"smtp_enabled":true,"smtp_username":"name"}`, 422, "Enter the password for this username.")
			patch(`{"resend_enabled":true}`, 422, "Resend API Key is required.")
		} else {
			patch(`{"smtp_enabled":true}`, 422, "The smtp_host field is required when smtp_enabled is true.")
		}
		if _, err := api.DB.Exec("UPDATE " + sqltext.Name(table) + " SET smtp_enabled=true"); err != nil {
			t.Fatal(err)
		}
		if instance {
			patch(`{"notification_from_name":"Alerts"}`, 200, "")
		} else {
			patch(`{"deployment_success_email_notifications":true}`, 200, "")
		}
		patch(`{"resend_enabled":true,"resend_api_key":"test","resend_from_address":"a@example.com","resend_from_name":"Team"}`, 200, "")
		patch(`{"resend_from_name":null}`, 422, "resend_from_name")
		var ok bool
		if err := api.DB.QueryRow("SELECT NOT smtp_enabled AND resend_enabled AND resend_from_name IS NOT NULL FROM " + sqltext.Name(table)).Scan(&ok); err != nil || !ok {
			t.Errorf("%s provider state: %v", table, err)
		}
	}
}

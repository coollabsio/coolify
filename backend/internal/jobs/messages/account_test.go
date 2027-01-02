package messages

import (
	"path/filepath"
	"testing"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/runtimestore"
	"app/internal/schema"
	"app/internal/sqltext"
	"go.laravel.com/crypt"
)

func TestTokenWarningWaitsForAnEnabledChannel(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	address := "sqlite:" + filepath.Join(dir, "tokens.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(ctx, address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	client, err := runtimestore.Open("sqlite:" + filepath.Join(dir, "queue.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := handoff.New(handoff.Config{Redis: client, Key: key, Prefix: "test", HorizonPrefix: "test", GoJobs: []string{"Notifications"}})
	if err != nil {
		t.Fatal(err)
	}
	deps := &live.Deps{DB: db, Write: &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}, Crypt: key}, Queue: queue, Now: func() time.Time { return time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC) }}
	exec := func(query sqltext.SQL) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO teams(id,name) VALUES (0,'Root')")
	exec("INSERT INTO team_user(team_id,user_id) VALUES (0,1)")
	exec("INSERT INTO webhook_notification_settings(team_id,webhook_enabled) VALUES (0,false)")
	exec(`INSERT INTO personal_access_tokens(tokenable_type,tokenable_id,name,token,team_id,created_at,expires_at)
 VALUES ('App\Models\User',1,'Test','hash','0','2026-01-01 00:00:00','2026-03-10 00:00:00')`)
	check := func(want int) {
		t.Helper()
		if err := warnAboutTokens(ctx, deps, nil); err != nil {
			t.Fatal(err)
		}
		var sent int
		if err := db.QueryRow("SELECT count(api_token_expiration_warning_sent_at) FROM personal_access_tokens").Scan(&sent); err != nil {
			t.Fatal(err)
		}
		jobs, err := runtimestore.Of(client).Next(ctx, queue.InboxName(), 2)
		if err != nil {
			t.Fatal(err)
		}
		if sent != want || len(jobs) != want {
			t.Fatalf("marked %d warnings sent and queued %d, want %d", sent, len(jobs), want)
		}
	}
	check(0)
	exec("UPDATE webhook_notification_settings SET webhook_enabled=true WHERE team_id=0")
	check(1)
	check(1)
}

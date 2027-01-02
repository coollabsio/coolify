package realtime

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"app/internal/database"
	"app/internal/sqltext"

	"github.com/gorilla/websocket"
)

func TestPrivateEventsStopWhenAccessEnds(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "events.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query sqltext.SQL) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE users(id INTEGER PRIMARY KEY, two_factor_confirmed_at TEXT)")
	exec("CREATE TABLE teams(id INTEGER PRIMARY KEY, is_two_factor_required BOOLEAN)")
	exec("CREATE TABLE team_user(id INTEGER PRIMARY KEY, team_id INTEGER, user_id INTEGER, role TEXT, access TEXT)")
	exec("CREATE TABLE projects(id INTEGER PRIMARY KEY,team_id INTEGER,uuid TEXT)")
	exec("CREATE TABLE environments(id INTEGER PRIMARY KEY,project_id INTEGER,uuid TEXT)")
	exec("CREATE TABLE applications(id INTEGER PRIMARY KEY,environment_id INTEGER,uuid TEXT,deleted_at TEXT)")
	exec("CREATE TABLE application_deployment_queues(application_id INTEGER,deployment_uuid TEXT)")
	exec("INSERT INTO users VALUES (7,NULL),(8,NULL)")
	exec("INSERT INTO teams VALUES (1,false)")
	exec("INSERT INTO projects VALUES (1,1,'project')")
	exec("INSERT INTO environments VALUES (1,1,'env')")
	exec("INSERT INTO applications VALUES (1,1,'app',NULL)")
	exec("INSERT INTO application_deployment_queues VALUES (1,'build')")
	cfg := testConfig
	cfg.DB = db
	s := New(cfg)
	server := httptest.NewServer(s)
	defer server.Close()
	for _, tc := range []struct {
		name, channel string
		change        sqltext.SQL
		idle          bool
	}{
		{"membership removed", "private-team.1", "DELETE FROM team_user WHERE user_id=7", false},
		{"idle member needs two-factor authentication", "private-team.1", "UPDATE teams SET is_two_factor_required=true WHERE id=1", true},
		{"deployment grant removed", "private-deployment.build", "UPDATE team_user SET access='[]' WHERE user_id=7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec("UPDATE teams SET is_two_factor_required=false")
			exec("UPDATE users SET two_factor_confirmed_at='2026-01-01' WHERE id=8")
			exec("DELETE FROM team_user")
			exec("INSERT INTO team_user VALUES (1,1,7,'member',NULL),(2,1,8,'member',NULL)")
			join := func(user string) *websocket.Conn {
				socket, id := dial(t, server.URL)
				data := marshal(map[string]string{"user_id": user})
				auth := "app-key:" + s.sign(id+":"+tc.channel+":"+data)
				if err := socket.WriteJSON(map[string]any{"event": "pusher:subscribe", "data": map[string]string{"channel": tc.channel, "auth": auth, "channel_data": data}}); err != nil {
					t.Fatal(err)
				}
				if m := read(t, socket); m.Event != "pusher_internal:subscription_succeeded" {
					t.Fatal(m)
				}
				return socket
			}
			removed, other := join("7"), join("8")
			s.broadcast(tc.channel, "", message{Event: "Before", Data: "{}"})
			if read(t, removed).Event != "Before" || read(t, other).Event != "Before" {
				t.Fatal("missing initial event")
			}
			exec(tc.change)
			if tc.idle {
				s.checkIdle(time.Now())
				if _, _, err := removed.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
					t.Fatalf("expected idle subscription to close, got %v", err)
				}
				return
			}
			s.broadcast(tc.channel, "", message{Event: "After", Data: "{}"})
			if read(t, other).Event != "After" {
				t.Fatal("other member lost access")
			}
			if _, _, err := removed.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
				t.Fatalf("expected revoked subscription to close, got %v", err)
			}
		})
	}
}

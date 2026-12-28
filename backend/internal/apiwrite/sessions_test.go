package apiwrite

import (
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"app/internal/access"
	"app/internal/phpserialize"
	"app/internal/websession"

	_ "github.com/jackc/pgx/v5/stdlib"
	"go.laravel.com/crypt"
)

func TestEndSessionsWaitsForTheCommit(t *testing.T) {
	dsn, cache := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_REDIS_URL")
	if dsn == "" || cache == "" {
		t.Skip("requires disposable PostgreSQL and Redis")
	}
	t.Setenv("SESSION_DRIVER", "redis")
	t.Setenv("COOLIFY_QUEUE_URL", cache)
	t.Setenv("REDIS_PREFIX", "end_sessions_")
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // The temporary table belongs to one connection.
	if _, err := db.Exec(`CREATE TEMPORARY TABLE sessions(id text, user_id bigint); INSERT INTO sessions VALUES('a',1),('b',2)`); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New("base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	store, err := websession.RedisFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Client.Close()
	session := store.Prefix + strings.Repeat("s", 40)
	payload := key.EncryptString(phpserialize.Text(phpserialize.From(map[string]any{websession.LoginKey: 1}).Encode()).Encode())
	if err := store.Client.Set(t.Context(), session, phpserialize.Text(payload).Encode(), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	left := func() (rows int, keys int64) {
		if err := db.QueryRow(`SELECT count(*) FROM sessions`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows, store.Client.Exists(t.Context(), session).Val()
	}
	s := &Service{DB: db, Crypt: key, Effects: &access.Effects{Writer: db, Redis: store.Client}}
	stop := errors.New("stop")
	err = s.InTx(t.Context(), func(u *Unit) error {
		if err := u.EndSessions(`SELECT $1::bigint`, 1); err != nil {
			return err
		}
		return stop
	})
	if rows, keys := left(); err != stop || rows != 2 || keys != 1 {
		t.Fatalf("a rollback must keep the sessions: %v, %d rows, %d keys", err, rows, keys)
	}
	if err := s.InTx(t.Context(), func(u *Unit) error { return u.EndSessions(`SELECT $1::bigint`, 1) }); err != nil {
		t.Fatal(err)
	}
	if rows, keys := left(); rows != 1 || keys != 0 {
		t.Fatalf("%d rows and %d keys are left", rows, keys)
	}
}

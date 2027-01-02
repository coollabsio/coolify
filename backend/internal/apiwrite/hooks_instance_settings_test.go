package apiwrite

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/handoff"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type jobList []handoff.Job

func (l *jobList) Push(_ context.Context, job handoff.Job) error {
	*l = append(*l, job)
	return nil
}

func TestServersFollowTheInstanceURL(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1) // The temporary tables belong to one connection.
	const old, custom = "http://203.0.113.10:8000", "https://custom.example.com"
	for _, query := range []sqltext.SQL{
		"CREATE TEMP TABLE instance_settings(id bigint,fqdn text,public_ipv4 text,public_ipv6 text,updated_at timestamp)",
		"CREATE TEMP TABLE servers(id bigint,uuid text,team_id bigint,name text,deleted_at timestamp)",
		"CREATE TEMP TABLE server_settings(id bigint,server_id bigint,sentinel_custom_url text,is_sentinel_enabled boolean,server_role text,updated_at timestamp)",
		"INSERT INTO instance_settings VALUES(0,NULL,'203.0.113.10','2001:db8::1',NULL)",
		"INSERT INTO servers SELECT n,'server-'||n,1,'server' FROM generate_series(0,3) n",
		"INSERT INTO server_settings VALUES(10,0,'" + old + "',true,'both'),(11,1,'" + old + "',true,'both'),(12,2,'" + custom + "',true,'both'),(13,3,'" + old + "',false,'both')",
	} {
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	var jobs jobList
	s := &Service{Effects: &access.Effects{Writer: db}, Queue: &jobs}
	change := func(field string, value any) string {
		t.Helper()
		jobs = nil
		if err := s.InTx(t.Context(), func(u *Unit) error {
			settings, err := u.Load("instance_settings", "id=0")
			if err != nil {
				return err
			}
			settings.SetRaw(field, value)
			return u.Save(settings)
		}); err != nil {
			t.Fatal(err)
		}
		var urls string
		if err := db.QueryRowContext(t.Context(), "SELECT string_agg(sentinel_custom_url,' ' ORDER BY server_id) FROM server_settings").Scan(&urls); err != nil {
			t.Fatal(err)
		}
		return urls
	}
	check := func(got string, want ...string) {
		t.Helper()
		if got != strings.Join(want, " ") {
			t.Fatalf("Sentinel URLs %q, want %q", got, want)
		}
	}

	check(change("public_ipv6", "2001:db8::2"), old, old, custom, old)
	if len(jobs) != 0 {
		t.Fatalf("an unchanged URL started %v", jobs)
	}
	// Server 0 is the Coolify host, and server 2 has its own URL.
	const domain = "https://coolify.example.com"
	check(change("fqdn", domain), old, domain, custom, domain)
	// Only server 1 runs Sentinel.
	if len(jobs) != 1 || jobs[0].Class != `App\Actions\Server\StartSentinel` || jobs[0].Args["server"] != handoff.Model("Server", 1) {
		t.Fatalf("jobs %v", jobs)
	}
	check(change("fqdn", nil), old, old, custom, old)
	check(change("public_ipv4", nil), old, "http://[2001:db8::2]:8000", custom, "http://[2001:db8::2]:8000")
	// Without a new URL, the servers keep the old one.
	check(change("public_ipv6", nil), old, "http://[2001:db8::2]:8000", custom, "http://[2001:db8::2]:8000")
}

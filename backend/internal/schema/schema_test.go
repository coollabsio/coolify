package schema

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// A new PHP migration needs its Go counterpart: scripts/convert-laravel-go-migrations writes it.
func TestEveryPHPMigrationHasACounterpart(t *testing.T) {
	sources, err := filepath.Glob("../../../database/migrations/*.php")
	if err != nil || len(sources) == 0 {
		t.Fatalf("no PHP migrations: %v", err)
	}
	var php []string
	for _, source := range sources {
		php = append(php, strings.TrimSuffix(filepath.Base(source), ".php"))
	}
	// The migrations of the v5 Nodes were never released. A few new migrations replace them (decision 0050), and this list
	// can only get shorter.
	list, err := os.ReadFile("testdata/pending-node-migrations.txt")
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(list))
	for _, name := range pending {
		if !slices.Contains(php, name) || slices.Contains(Names(), name) {
			t.Errorf("remove %s from pending-node-migrations.txt", name)
		}
	}
	for _, name := range php {
		if !slices.Contains(Names(), name) && !slices.Contains(pending, name) {
			t.Errorf("%s has no Go counterpart. Run scripts/convert-laravel-go-migrations.", name)
		}
	}
	for _, name := range Names() {
		if !slices.Contains(php, name) {
			t.Errorf("%s has no PHP migration, so PHP cannot take over the database.", name)
		}
	}
}

// The migrations run in the order of their names, and "laravel make:migration" adds a file and its line in All.
func TestEveryFileIsInTheList(t *testing.T) {
	if !slices.IsSorted(Names()) {
		t.Error("migrations.All is not in the order of the names")
	}
	files, err := filepath.Glob("../../database/migrations/20*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(Names()) {
		t.Errorf("%d files for %d migrations", len(files), len(Names()))
	}
	for _, file := range files {
		// "_migration" keeps Go from reading the end of the name as an operating system.
		name := strings.TrimSuffix(filepath.Base(file), ".go")
		if !slices.Contains(Names(), name) && !slices.Contains(Names(), strings.TrimSuffix(name, "_migration")) {
			t.Errorf("%s is not in migrations.All", name)
		}
		if source, err := os.ReadFile(file); err != nil || strings.Contains(string(source), "// CHECK: ") {
			t.Errorf("nobody finished the converted file %s (%v)", name, err)
		}
	}
}

// testDatabase is an empty database on the server of TEST_DATABASE_URL.
type testDatabase struct {
	*sql.DB
	conn *db.DB
	t    *testing.T
	key  *crypt.Encrypter
}

func newDatabase(t *testing.T) *testDatabase {
	server := os.Getenv("TEST_DATABASE_URL")
	if server == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	address, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("pgx", server)
	if err != nil {
		t.Fatal(err)
	}
	name := "schema_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec("CREATE DATABASE " + name + " TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	address.Path = "/" + name
	settings := address.Query()
	settings.Set("session_replication_role", "replica") // The rows of the tests have no parents.
	address.RawQuery = settings.Encode()
	conn, err := Open(address.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
			t.Error(err)
		}
		admin.Close()
	})
	t.Setenv("COOLIFY_ROOT", "../../..")
	t.Setenv("APP_KEY", "base64:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	key, err := cryptreader.New()
	if err != nil {
		t.Fatal(err)
	}
	return &testDatabase{DB: conn.Pool(), conn: conn, t: t, key: key}
}

// migrate runs the migrations up to one, or all, and returns the log.
func (d *testDatabase) migrate(until string) (string, error) {
	var log strings.Builder
	m := &Migrator{
		DB: d.conn,
		Services: migrations.Services{
			Write: &apiwrite.Service{DB: d.DB, Crypt: d.key, Clock: time.Now, Effects: &access.Effects{Writer: d.DB}},
			Log:   func(format string, args ...any) { fmt.Fprintf(&log, format+"\n", args...) },
		},
		until: until,
	}
	err := m.Run(d.t.Context())
	return log.String(), err
}

func (d *testDatabase) mustMigrate(until string) {
	d.t.Helper()
	if _, err := d.migrate(until); err != nil {
		d.t.Fatal(err)
	}
}

func (d *testDatabase) exec(query string, args ...any) {
	d.t.Helper()
	if _, err := d.Exec(query, args...); err != nil {
		d.t.Fatalf("%s: %v", query, err)
	}
}

func (d *testDatabase) text(query string, args ...any) string {
	d.t.Helper()
	var value sql.NullString
	if err := d.QueryRow(query, args...).Scan(&value); err != nil {
		d.t.Fatalf("%s: %v", query, err)
	}
	return value.String
}

func (d *testDatabase) want(want, query string, args ...any) {
	d.t.Helper()
	if got := d.text(query, args...); got != want {
		d.t.Errorf("%s gives %q, want %q", query, got, want)
	}
}

func TestTwoContainersMigrateAtTheSameTime(t *testing.T) {
	d := newDatabase(t)
	logs, failures := make([]string, 2), make([]error, 2)
	var runs sync.WaitGroup
	for i := range logs {
		runs.Go(func() { logs[i], failures[i] = d.migrate("") })
	}
	runs.Wait()
	if err := errors.Join(failures...); err != nil {
		t.Fatal(err)
	}
	idle := 0
	for _, log := range logs {
		if strings.HasSuffix(log, "Nothing to migrate.\n") {
			idle++
		}
	}
	if idle != 1 {
		t.Errorf("%d of 2 runs had nothing to do, want 1", idle)
	}
	d.want(fmt.Sprintf("%d %d 1", len(Names()), len(Names())), "SELECT count(*) || ' ' || count(DISTINCT migration) || ' ' || max(batch) FROM migrations")
}

func TestFailedMigrationLeavesNothingAndRunsAgain(t *testing.T) {
	d := newDatabase(t)
	const failing = "2026_12_01_210553_add_unique_team_key_index_to_shared_environment_variables_table"
	d.mustMigrate("2026_11_30")
	for id := 1; id <= 4; id++ {
		d.exec("INSERT INTO shared_environment_variables (id, key, value, type, team_id) VALUES ($1, 'A', 'x', 'team', $2)", id, 1+id/3)
	}
	// The migration can rename the duplicate of the first team, and then not the one of the second.
	d.exec("ALTER TABLE shared_environment_variables ADD CONSTRAINT refused CHECK (team_id = 1 OR key = 'A')")
	if _, err := d.migrate(""); err == nil || !strings.Contains(err.Error(), failing) {
		t.Fatalf("the run gives %v, want an error with the name of the migration", err)
	}
	const keys = "SELECT string_agg(key, ' ' ORDER BY id) FROM shared_environment_variables"
	d.want("A A A A", keys)
	d.want("0", "SELECT count(*) FROM migrations WHERE migration = $1", failing)

	d.exec("ALTER TABLE shared_environment_variables DROP CONSTRAINT refused")
	d.mustMigrate("")
	d.want("A_DUPLICATE_1 A A_DUPLICATE_3 A", keys)
	d.want(fmt.Sprint(len(Names())), "SELECT count(*) FROM migrations")
}

// PHP leaves out these indexes when PostgreSQL cannot build one, and so does Go. The other index of the file is there.
func TestOptionalIndexIsLeftOut(t *testing.T) {
	d := newDatabase(t)
	d.mustMigrate("2026_12_18")
	d.exec("ALTER TABLE audit_events RENAME COLUMN actor_id TO old_actor_id")
	d.exec("ALTER TABLE audit_events ADD COLUMN actor_id point") // A type without a btree index.
	log, err := d.migrate("2026_12_19_120000_index_audit_events_for_user_deletion")
	if err != nil || !strings.Contains(log, "left out") {
		t.Fatalf("the run gives %v and the log %q", err, log)
	}
	d.want("1", "SELECT count(*) FROM migrations WHERE migration LIKE '2026_12_19%'")
	d.want("1", "SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_audit_events_user_references'")
}

// PHP of today cannot upgrade the rows of these releases, so scripts/test-laravel-go-schema cannot compare them.
func TestRowsOfTheFirstReleases(t *testing.T) {
	d := newDatabase(t)
	plain := func(want, query string) {
		t.Helper()
		if got, err := d.key.DecryptString(d.text(query)); err != nil || got != want {
			t.Errorf("%s gives %q (%v), want %q", query, got, err, want)
		}
	}

	d.mustMigrate("2023_07_27_182012")
	d.exec(`INSERT INTO teams (id, name, smtp, discord) VALUES (7, 'Ops', '{"enabled":true,"host":"mail.example.com","port":25,"password":"pw"}', '{"enabled":true,"webhook_url":"https://discord.example.com/x"}')`)

	d.mustMigrate("2024_08_09_215658")
	d.exec("INSERT INTO server_settings (server_id, cleanup_after_percentage, is_force_cleanup_enabled) VALUES (3, 55, true)")

	d.mustMigrate("2024_09_16_111427")
	d.exec("INSERT INTO private_keys (id, uuid, name, private_key, team_id) VALUES (4, 'k', 'key', 'secret key', 7)")

	d.mustMigrate("2024_10_16_120025")
	d.exec("INSERT INTO standalone_redis (id, uuid, name, redis_password, destination_type, destination_id, environment_id) VALUES (5, 'r', 'redis', 'pass', 'x', 1, 1)")

	d.mustMigrate("")
	d.want("true 25", "SELECT smtp_enabled || ' ' || smtp_port FROM email_notification_settings WHERE team_id = 7")
	plain("mail.example.com", "SELECT smtp_host FROM email_notification_settings WHERE team_id = 7")
	plain("pw", "SELECT smtp_password FROM email_notification_settings WHERE team_id = 7")
	plain("https://discord.example.com/x", "SELECT discord_webhook_url FROM discord_notification_settings WHERE team_id = 7")
	d.want("true 55", "SELECT force_docker_cleanup || ' ' || docker_cleanup_threshold FROM server_settings WHERE server_id = 3")
	plain("secret key", "SELECT private_key FROM private_keys WHERE id = 4")
	plain(`s:4:"pass";`, "SELECT value FROM environment_variables WHERE key = 'REDIS_PASSWORD' AND resourceable_id = 5")
	plain(`s:7:"default";`, `SELECT value FROM environment_variables WHERE key = 'REDIS_USERNAME' AND resourceable_type = 'App\Models\StandaloneRedis'`)
}

func TestDeadlockIsRetriedAndOtherErrorsAreNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &Migrator{Services: migrations.Services{Log: t.Logf}}
		for _, c := range []struct {
			err  error
			want int
		}{{&db.QueryError{Failure: db.Deadlock}, deadlockAttempts}, {&db.QueryError{Failure: db.UniqueViolation}, 1}} {
			attempts := 0
			err := m.retry(context.Background(), func() error {
				attempts++
				return fmt.Errorf("wrapped: %w", c.err)
			})
			if err == nil || attempts != c.want {
				t.Errorf("%v: %d attempts and %v, want %d and an error", c.err, attempts, err, c.want)
			}
		}
		attempts := 0
		err := m.retry(context.Background(), func() error {
			if attempts++; attempts == 1 {
				return &db.QueryError{Failure: db.Deadlock}
			}
			return nil
		})
		if err != nil || attempts != 2 {
			t.Errorf("%d attempts and %v after one deadlock, want 2 and no error", attempts, err)
		}
	})
}

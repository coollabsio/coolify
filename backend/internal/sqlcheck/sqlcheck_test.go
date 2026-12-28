// Package sqlcheck lets PostgreSQL check the fixed SQL of the module, so that a wrong table, column or parameter fails a test and
// not production.
package sqlcheck

import (
	"context"
	"crypto/rand"
	"errors"
	"go/token"
	"go/types"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/schema"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Production sends a statement to PostgreSQL without parameter types and uses the types of the reply. This test does the same, so
// each error is one that production gets too, also "could not determine data type of parameter $1": a cast like $1::text fixes it.
func TestFixedSQLMatchesTheSchema(t *testing.T) {
	conn := migrated(t)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	c, err := collect(root)
	if err != nil {
		t.Fatal(err)
	}
	// Also check the team conditions that no call uses yet.
	for model, table := range c.tables {
		if condition := c.teamConditions[model]; condition != "" {
			c.found = append(c.found, statement{token.Position{Filename: model}, "SELECT 1 FROM " + table + " WHERE " + condition, 1})
		}
	}
	uncounted := 0
	for _, s := range c.found {
		at, _ := filepath.Rel(root, s.at.String())
		if strings.HasPrefix(at, "internal/schema/sqlite.go:") {
			continue
		}
		prepared, err := conn.Prepare(t.Context(), "", s.text)
		if err != nil {
			if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
				t.Errorf("%s: %s (SQLSTATE %s)\n%s", at, pg.Message, pg.Code, s.text)
				continue
			}
			t.Fatalf("%s: %v\n%s", at, err, s.text)
		}
		if s.args == unknown {
			uncounted++
		} else if want := len(prepared.ParamOIDs); s.args != want {
			t.Errorf("%s: the call has %d arguments, the SQL has %d parameters\n%s", at, s.args, want, s.text)
		}
	}
	for name := range c.unused {
		t.Errorf("no call of %s found: update modelSinks", name)
	}
	t.Logf("%d statements checked, %d of them without the number of arguments. %d calls skipped: they build the SQL at run time.",
		len(c.found), uncounted, c.skipped)
}

// *Server has the methods of Server, so models.Update(ctx, &list[0], …) also builds for a list of pointers, and then panics.
func TestModelsAreNotPointers(t *testing.T) {
	c, err := collect("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range c.packages {
		for name, instance := range p.Instances {
			used := p.Uses[name]
			if used == nil || used.Pkg() == nil || used.Pkg().Path() != "app/models" || instance.TypeArgs.Len() == 0 {
				continue
			}
			if _, pointer := instance.TypeArgs.At(0).(*types.Pointer); pointer {
				t.Errorf("%s: %s of a pointer to a pointer", c.files.Position(name.Pos()), name.Name)
			}
		}
	}
}

// migrated connects to a new database with the current schema, on the server of TEST_DATABASE_URL.
func migrated(t *testing.T) *pgx.Conn {
	server := os.Getenv("TEST_DATABASE_URL")
	if server == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	address, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	name := "sqlcheck_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+name+" TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		admin.Close(ctx)
	})
	address.Path = "/" + name
	db, err := schema.Open(address.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Setenv("COOLIFY_ROOT", "../../..")
	t.Setenv("APP_KEY", "base64:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	key, err := cryptreader.New()
	if err != nil {
		t.Fatal(err)
	}
	pool := db.Pool()
	migrator := &schema.Migrator{DB: db, Services: migrations.Services{
		Write: &apiwrite.Service{DB: pool, Crypt: key, Clock: time.Now, Effects: &access.Effects{Writer: pool}},
		Log:   func(string, ...any) {},
	}}
	if err := migrator.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), address.String())
	if err != nil {
		t.Fatal(err)
	}
	// The isolated comparison of internal/maintenance has one more table: tests/Feature/LaravelGoMaintenanceTest.php.
	_, err = conn.Exec(t.Context(), "CREATE TABLE maintenance_pilot (task text PRIMARY KEY, owner text NOT NULL, last_run_at timestamptz)")
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

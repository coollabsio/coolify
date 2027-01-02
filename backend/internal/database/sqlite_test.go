package database

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/sqltext"
)

func opened(t *testing.T) (*sqltext.DB, context.Context) {
	db, err := Open("sqlite:"+filepath.Join(t.TempDir(), "test.sqlite"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// A write that waits for its own transaction would need lockWait. No test may come near it.
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(stop)
	must(t, db, ctx, `CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, enabled BOOLEAN, at TIMESTAMP, data JSON TEXT)`)
	return db, ctx
}

type runner interface {
	ExecContext(ctx context.Context, query sqltext.SQL, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query sqltext.SQL, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query sqltext.SQL, args ...any) *sql.Row
}

func must(t *testing.T, db runner, ctx context.Context, query sqltext.SQL, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, db runner, ctx context.Context) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, "SELECT name FROM items ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	list := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		list = append(list, name)
	}
	return list
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("the rows are %v, not %v", got, want)
	}
}

const insert = "INSERT INTO items (name) VALUES ($1)"

func TestASingleWriteOfAUnitDoesNotWaitForItsTransaction(t *testing.T) {
	db, ctx := opened(t)
	unit := WithUnit(ctx)
	tx, _ := db.BeginTx(unit, nil)
	must(t, tx, unit, insert, "in the transaction")
	must(t, db, unit, insert, "on another connection")
	expect(t, names(t, db, ctx))
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	expect(t, names(t, db, ctx), "in the transaction", "on another connection")
	must(t, db, unit, insert, "after the commit")
}

func TestANestedTransactionBelongsToTheOneAroundIt(t *testing.T) {
	db, ctx := opened(t)
	outer := WithUnit(ctx)
	tx, _ := db.BeginTx(outer, nil)
	must(t, tx, outer, insert, "outer")
	for _, keep := range []bool{true, false} {
		inner := WithUnit(outer)
		nested, _ := db.BeginTx(inner, nil)
		must(t, nested, inner, insert, fmt.Sprintf("nested %v", keep))
		end := nested.Rollback
		if keep {
			end = nested.Commit
		}
		if err := end(); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	expect(t, names(t, db, ctx), "outer", "nested true")
}

// Units commit before slow work and start the next transaction at once, and many only read.
func TestATransactionThatOnlyReadsBlocksNobody(t *testing.T) {
	db, ctx := opened(t)
	reader, _ := db.BeginTx(WithUnit(ctx), nil)
	defer reader.Rollback()
	expect(t, names(t, reader, ctx))
	must(t, db, ctx, insert, "written meanwhile")
	expect(t, names(t, reader, ctx), "written meanwhile")
	must(t, reader, ctx, insert, "then the reader writes")
}

func TestParallelTransactionsLoseNoWrite(t *testing.T) {
	db, ctx := opened(t)
	must(t, db, ctx, "INSERT INTO items (id,name) VALUES (1,'0')")
	var group sync.WaitGroup
	for range 40 {
		group.Go(func() {
			for range 25 {
				tx, err := db.BeginTx(WithUnit(ctx), nil)
				if err != nil {
					t.Error(err)
					return
				}
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT name FROM items WHERE id=$1 FOR UPDATE", 1).Scan(&count); err != nil {
					t.Error(err)
				}
				if _, err := tx.ExecContext(ctx, "UPDATE items SET name=$1 WHERE id=1", fmt.Sprint(count+1)); err != nil {
					t.Error(err)
				}
				if err := tx.Commit(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	expect(t, names(t, db, ctx), "1000")
}

func TestValuesComeBackAsFromPostgreSQL(t *testing.T) {
	db, ctx := opened(t)
	at := time.Date(2026, 5, 4, 3, 2, 1, 0, time.FixedZone("", 7200))
	must(t, db, ctx, "INSERT INTO items (name,enabled,at,data) VALUES ($1,$2,$3,$4)", "a", true, at, []byte(`{"on":true,"n":5}`))
	var enabled, on any
	var last time.Time
	var none *time.Time
	var list []string
	var data any
	err := db.QueryRowContext(ctx, `SELECT enabled, max(at), NULL::timestamp, ARRAY['x','y'], data, data->>'on' FROM items
 WHERE name=ANY($1) AND data->>'n'=$2 AND at < $3::timestamp + interval '1 minute'`, []string{"a", "b"}, "5", at).Scan(&enabled, &last, &none, &list, &data, &on)
	if err != nil {
		t.Fatal(err)
	}
	if enabled != true || !last.Equal(at) || none != nil || !slices.Equal(list, []string{"x", "y"}) || string(data.([]byte)) != `{"on":true,"n":5}` || on != "true" {
		t.Errorf("%v %v %v %v %s %v", enabled, last, none, list, data, on)
	}
}

func TestExpressionsAnswerAsPostgreSQL(t *testing.T) {
	db, ctx := opened(t)
	for text, want := range map[sqltext.SQL]string{ // The answers are those of PostgreSQL 15.
		`SELECT CASE WHEN 'ABC' LIKE 'abc' THEN 'yes' ELSE 'no' END`:                                    "no",
		`SELECT CASE WHEN 'ABC' ILIKE 'a_c' THEN 'yes' ELSE 'no' END`:                                   "yes",
		`SELECT CASE WHEN 'a_c' LIKE 'a\_c' AND 'abc' NOT LIKE 'a\_c' THEN 'yes' ELSE 'no' END`:         "yes",
		`SELECT string_agg(v, ',' ORDER BY v) FROM (SELECT 'b' v UNION SELECT 'a' UNION SELECT NULL) x`: "a,b",
		`SELECT COALESCE(v,'null') FROM (SELECT 'b' v UNION SELECT NULL) x ORDER BY v LIMIT 1`:          "b",
		`SELECT COALESCE(v,'null') FROM (SELECT 'b' v UNION SELECT NULL) x ORDER BY v DESC LIMIT 1`:     "null",
		`SELECT '{"a":{"b":false}}'::jsonb #>> '{a,b}'`:                                                 "false",
		`SELECT ('{"a":1}'::jsonb || '{"b":[2]}'::jsonb)->'b'->>0`:                                      "2",
		`SELECT (('{"a":1}'::jsonb || '{"b":2}'::jsonb) || '{"c":3}'::jsonb)->>'b'`:                     "2",
		`SELECT 'a' || 1 || 'b'`:            "a1b",
		`SELECT GREATEST(1, NULL, 3)::text`: "3",
		`SELECT to_char('2026-05-04 03:02:01'::timestamp - make_interval(hours => 4), 'YYYY-MM-DD HH24:MI:SS')`: "2026-05-03 23:02:01",
		`SELECT left('héllo', 2)`: "hé",
		`SELECT (jsonb_build_object('a',1) || CASE WHEN 'x' IN ('x') THEN jsonb_build_object('b',true) ELSE '{}'::jsonb END)->>'b'`: "true",
		`SELECT COALESCE((to_jsonb(r)-'b')->>'b','gone') FROM (SELECT 1 AS a, true AS b) r`:                                         "gone",
		`SELECT row_to_json(r)->>'b' FROM (SELECT 1 AS a, 2=2 AS b) r`:                                                              "true",
		`SELECT row_to_json(v)->>'n' FROM (SELECT 'x' AS name) i CROSS JOIN LATERAL (SELECT i.name||'y' AS n) v`:                    "xy",
		`SELECT v FROM (SELECT 'a' v UNION SELECT 'b') x ORDER BY v DESC LIMIT NULLIF(0, 0) OFFSET 1`:                               "a",
		`SELECT row_to_json(r)->>'n' FROM (SELECT '5.0'::float8 AS n) r`:                                                            "5",
		`SELECT COALESCE(json_agg(v)::text, 'none') FROM (SELECT 1 AS v) x WHERE v = 2`:                                             "none",
		`SELECT b FROM (SELECT 1, 'two' UNION ALL SELECT 3, 'four') r(a, b) WHERE r.a=3`:                                            "four",
	} {
		var got string
		if err := db.QueryRowContext(ctx, text).Scan(&got); err != nil || got != want {
			t.Errorf("%s gives %q, not %q: %v", text, got, want, err)
		}
	}
	if _, err := db.QueryContext(ctx, "SELECT DISTINCT ON (id) id FROM items"); err == nil || !strings.Contains(err.Error(), "DISTINCT ON") {
		t.Errorf("a statement that SQLite does not have gives %v", err)
	}
}

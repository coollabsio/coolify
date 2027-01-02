package sqlcheck

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/database"
	"app/internal/schema"
)

var parameters = regexp.MustCompile(`\$(\d+)`)

// SQLite must understand each fixed statement after the translation of internal/database.
func TestFixedSQLRunsOnSQLite(t *testing.T) {
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	c, err := collect()
	if err != nil {
		t.Fatal(err)
	}
	seen, failed := map[string]bool{}, 0
	for _, s := range c.found {
		at, _ := filepath.Rel(root, s.at.Filename)
		if seen[s.text] || at == "internal/schema/schema.go" || strings.HasPrefix(at, "internal/schema/baseline/") || strings.HasPrefix(at, "internal/runtimestore/") || s.text == "SHOW server_version" { // Only for PostgreSQL, or for other files.
			continue
		}
		seen[s.text] = true
		count := 0
		for _, match := range parameters.FindAllStringSubmatch(s.text, -1) {
			n, _ := strconv.Atoi(match[1])
			count = max(count, n)
		}
		rows, err := db.Raw().QueryContext(t.Context(), "EXPLAIN "+s.text, make([]any, count)...)
		if err == nil {
			for rows.Next() {
			}
			err = rows.Err()
			rows.Close()
		}
		if err != nil {
			failed++
			t.Errorf("%s:%d: %v", at, s.at.Line, err)
		}
	}
	t.Logf("%d of %d statements fail", failed, len(seen))
}

package databaseimport

import (
	"strings"
	"testing"
)

func TestSinglePostgresRestoreTarget(t *testing.T) {
	db := Target{Type: "standalone-postgresql"}
	options := Options{PostgresDatabase: "reports-2026"}
	for _, replace := range []bool{false, true} {
		options.ReplaceExisting = replace
		for _, create := range []bool{false, true} {
			options.CreateDatabase = create
			command := Preview(db, options)
			if !strings.Contains(command, "db='reports-2026'") || strings.Contains(command, `createdb -U "$pg_user" "$db"`) != create {
				t.Errorf("unexpected restore target for replace=%t create=%t", replace, create)
			}
		}
	}
	for _, invalid := range []Options{{PostgresDatabase: "template1"}, {PostgresDatabase: "--help"}, {PostgresDatabase: "bad;name"}, {CreateDatabase: true}, {DumpAll: true, PostgresDatabase: "reports"}} {
		if Preview(db, invalid) != "" || invalid.source().checkTarget("postgresql") == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

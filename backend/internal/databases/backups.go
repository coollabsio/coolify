package databases

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
)

// CheckDatabaseNames is validateDatabasesBackupInput(). Its error is the message for the user.
func CheckDatabaseNames(value any) error {
	if !apiwrite.Bool(value) {
		return nil
	}
	for entry := range strings.SplitSeq(apiwrite.String(value), "|") {
		entry = phpvalue.Trim(entry)
		names, context := entry, "database name"
		if database, collections, ok := strings.Cut(entry, ":"); ok {
			if err := dockerconf.ShellSafePath(database, context); err != nil {
				return err
			}
			names, context = collections, "collection name"
		}
		for name := range strings.SplitSeq(names, ",") {
			if err := dockerconf.ShellSafePath(phpvalue.Trim(name), context); err != nil {
				return err
			}
		}
	}
	return nil
}

// BackupColumn tells whether a standalone database supports backups, and the column with the database that a new schedule
// backs up, or "".
func BackupColumn(database *apiwrite.Record) (supported bool, column string) {
	e := EngineOf(database)
	return e.Backups, e.DatabaseName
}

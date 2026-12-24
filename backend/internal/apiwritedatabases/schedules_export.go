package apiwritedatabases

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
)

// CheckDatabaseNames is validateDatabasesBackupInput(). Its error is the message for the user.
func CheckDatabaseNames(value any) error {
	if !apiwrite.Bool(value) {
		return nil
	}
	for entry := range strings.SplitSeq(apiwrite.String(value), "|") {
		entry = strings.Trim(entry, " \n\r\t\v\x00")
		names, context := entry, "database name"
		if database, collections, ok := strings.Cut(entry, ":"); ok {
			if err := dockerconf.ShellSafePath(database, context); err != nil {
				return err
			}
			names, context = collections, "collection name"
		}
		for name := range strings.SplitSeq(names, ",") {
			if err := dockerconf.ShellSafePath(strings.Trim(name, " \n\r\t\v\x00"), context); err != nil {
				return err
			}
		}
	}
	return nil
}

// BackupColumn tells whether a standalone database supports backups, and the column with the database that a new schedule
// backs up, or "".
func BackupColumn(database *apiwrite.Record) (supported bool, column string) {
	e := engineOf(database)
	return e.backups, e.databaseName
}

package vulnerabilities

import (
	"database/sql"
	"net/http"
)

// StoredStatus is SecurityStatus::stored($resource)->status->value. kind is application, database or service.
func StoredStatus(r *http.Request, db *sql.DB, team int64, kind, uuid string) (string, error) {
	l, err := begin(r, db, team)
	if err != nil {
		return "", err
	}
	defer l.tx.Rollback()
	found, err := l.resources(kind, uuid)
	if err != nil || len(found) == 0 {
		return "not_checked", err
	}
	if err := l.owners(found, false); err != nil {
		return "", err
	}
	status, _, _, err := l.stored(found[0])
	return status.status, err
}

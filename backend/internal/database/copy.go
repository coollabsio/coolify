package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"modernc.org/sqlite"

	"app/internal/sqltext"
)

func sqlitePath(address string) string {
	return strings.TrimPrefix(strings.TrimPrefix(address, "sqlite:"), "//")
}

// CopySQLite writes a consistent copy of the database into a new or empty file. Coolify can run during it.
// It does not create a missing database.
func CopySQLite(ctx context.Context, address, target string) error {
	db, err := sql.Open("sqlite", sqliteFile(sqlitePath(address), "mode", "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "VACUUM INTO $1", target)
	return err
}

// ReplaceSQLite puts the content of a copy into the database, in one transaction. A program with the open database reads the new
// content after it. check gets the copy first, and its error stops the change.
func ReplaceSQLite(ctx context.Context, address, source string, check func(copied *sqltext.DB) error) error {
	copied, err := sql.Open("sqlite", sqliteFile(source, "mode", "ro"))
	if err != nil {
		return err
	}
	defer copied.Close()
	var state string
	if err := copied.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&state); err != nil {
		return fmt.Errorf("the file is not a SQLite database: %w", err)
	}
	if state != "ok" {
		return errors.New("the file is damaged: " + state)
	}
	if err := check(sqltext.New(copied)); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteFile(sqlitePath(address), "_pragma", "journal_mode(wal)"))
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(real any) error {
		target, ok := real.(interface {
			NewRestore(source string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver cannot restore")
		}
		restore, err := target.NewRestore(sqliteFile(source, "mode", "ro"))
		if err != nil {
			return err
		}
		for deadline := time.Now().Add(lockWait); ; {
			_, err = restore.Step(-1) // All pages, so another program never sees a part of them.
			if Code(err) != "55P03" || time.Now().After(deadline) || ctx.Err() != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		return errors.Join(err, restore.Finish())
	})
}

func sqliteFile(path, name, value string) string {
	query := url.Values{name: {value}}
	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", lockWait.Milliseconds()))
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + query.Encode()
}

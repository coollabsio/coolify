package operator

import (
	"bufio"
	"compress/gzip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/database"
	"app/internal/sqltext"
)

func init() {
	add(Command{Name: "db:dump", Offline: true, Help: "Write a compressed copy of the SQLite database to the standard output", Run: dumpSQLite})
	add(Command{Name: "db:restore", Offline: true, Help: "Replace the SQLite database with a copy from the standard input", Run: restoreSQLite})
}

// sqliteAddress also returns the directory of the file, which has space for copies.
func sqliteAddress(c *Console) (address, directory string, err error) {
	address = config.Get().Database.URL
	if !database.IsSQLite(address) {
		return "", "", errors.New("Coolify uses PostgreSQL. Use pg_dump and pg_restore in the coolify-db container")
	}
	return address, filepath.Dir(strings.TrimPrefix(address, "sqlite:")), nil
}

func dumpSQLite(c *Console) error {
	address, directory, err := sqliteAddress(c)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, "dump-*")
	if err != nil {
		return err
	}
	defer file.Close()
	err = database.CopySQLite(c, address, file.Name())
	// The open file stays readable, so no copy is left when the reader stops.
	if err := cmpErr(err, os.Remove(file.Name())); err != nil {
		return err
	}
	out := gzip.NewWriter(c.Out)
	_, err = io.Copy(out, file)
	return cmpErr(err, out.Close())
}

func restoreSQLite(c *Console) error {
	address, directory, err := sqliteAddress(c)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, "restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	in := bufio.NewReader(c.In)
	var content io.Reader = in
	if start, _ := in.Peek(2); string(start) == "\x1f\x8b" {
		if content, err = gzip.NewReader(in); err != nil {
			return err
		}
	}
	size, err := io.Copy(file, content)
	if err != nil {
		return fmt.Errorf("cannot read the copy, so nothing was changed: %w", err)
	}
	if size == 0 {
		return errors.New("the standard input is empty. Use: docker exec -i coolify coolify db:restore < backup.gz")
	}
	// A second restore must not replace the copy of the first one, which can be the only one of the original database.
	previous := filepath.Join(directory, "before-restore-"+time.Now().UTC().Format("20060102-150405")+".sqlite")
	err = database.ReplaceSQLite(c, address, file.Name(), func(copied *sqltext.DB) error {
		if err := readable(c, copied); err != nil {
			return err
		}
		return database.CopySQLite(c, address, previous)
	})
	if err != nil {
		return fmt.Errorf("cannot restore the database: %w", err)
	}
	c.Line("Restored the database. The database from before is in %s in the container.", previous)
	c.Line("Restart Coolify now: docker restart coolify")
	return nil
}

// readable refuses a copy that is not from Coolify, or that has another APP_KEY: Coolify could read no secret of it.
func readable(c *Console, copied *sqltext.DB) error {
	var secret string
	err := copied.QueryRowContext(c, "SELECT private_key FROM private_keys WHERE EXISTS (SELECT 1 FROM migrations) ORDER BY id LIMIT 1").Scan(&secret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the file is not a database of Coolify: %w", err)
	}
	key, err := cryptreader.New()
	if err != nil {
		return err
	}
	if _, err := key.DecryptString(secret); err != nil {
		return errors.New("the copy has secrets of another APP_KEY. Set the APP_KEY of the backup in /data/coolify/source/.env first, or add it to APP_PREVIOUS_KEYS")
	}
	return nil
}

// Package dbstart starts standalone databases and their public port proxies on real servers. It ports App\Actions\Database
// and App\Jobs\DatabaseStartJob.
package dbstart

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/serverstate"
	"app/internal/stopping"
)

const databaseDirectory = "/data/coolify/databases/"

var (
	// ErrRunInPHP means that the database needs a feature that Go does not have. Nothing changed yet.
	ErrRunInPHP = errors.New("PHP starts this database")
	// ErrMissing means that the row of the database is gone.
	ErrMissing = errors.New("the database no longer exists")

	errNoServer = errors.New("the database has no server")
)

// StartError is a DatabaseStartException: a reason that the start log shows to the user.
type StartError struct{ Message string }

func (e *StartError) Error() string { return e.Message }

// Deps is what a start needs.
type Deps struct{ *serverstate.Env }

// Database is a standalone database with its parents. The record keeps the values from the start of the job, as the PHP
// model does.
type Database struct {
	*apiwrite.Record
	engine  string // postgresql
	class   string // StandalonePostgresql
	team    int64
	server  *stopping.Server
	network string

	project, environment string
}

// Load reads a database by its class name in App\Models.
func Load(ctx context.Context, d Deps, model string, id int64) (*Database, error) {
	table := stopping.Tables[model]
	if table == "" || !strings.HasPrefix(model, "Standalone") {
		return nil, errors.New("unknown database class")
	}
	db := &Database{class: model, engine: strings.ToLower(strings.TrimPrefix(model, "Standalone"))}
	var server sql.NullInt64
	var network sql.NullString
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("standalone_"+db.engine, "id", "id=$1", id)
		if err != nil || len(rows) == 0 {
			return errors.Join(err, ErrMissing)
		}
		db.Record = rows[0]
		return u.Tx.QueryRowContext(ctx, `SELECT p.team_id, p.name, e.name, coalesce(d.server_id, w.server_id), coalesce(d.network, w.network)
 FROM `+table+` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker' WHERE r.id=$1`, id).
			Scan(&db.team, &db.project, &db.environment, &server, &network)
	})
	if err != nil {
		return nil, err
	}
	db.network = network.String
	if server.Valid {
		db.server, err = stopping.LoadServer(ctx, d.DB, server.Int64, false)
	}
	if err == nil && db.server == nil {
		err = errNoServer
	}
	return db, err
}

func (db *Database) directory() string { return databaseDirectory + db.UUID() }

// is tells if one of the engines runs this database.
func (db *Database) is(engines ...string) bool {
	for _, engine := range engines {
		if db.engine == engine {
			return true
		}
	}
	return false
}

// conf is the custom configuration, empty when PHP finds it empty().
func (db *Database) conf(field string) string {
	if text := db.Text(field); text != "0" {
		return text
	}
	return ""
}

// volumes reads the persistent volumes or the files of the database.
func (db *Database) volumes(u *apiwrite.Unit, kind string) ([]*apiwrite.Record, error) {
	return u.List(kind, "id", "resource_type=$1 AND resource_id=$2", db.Model.Class, db.ID())
}

var remoteSecret = regexp.MustCompile(`\{\{\s*vault\.(?:([a-z0-9][a-z0-9_-]{0,62})\.)?([A-Za-z0-9_]+)\s*\}\}`)

// NeedsPHP tells if a variable reads a secret manager, which only PHP can do.
func (db *Database) NeedsPHP(ctx context.Context, d Deps) (needs bool, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		variables, err := db.variables(u)
		if err != nil {
			return err
		}
		linked, err := u.Exists("secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2", db.Model.Class, db.ID())
		for _, v := range variables {
			if remoteSecret.MatchString(v.value) && (linked || !apiwrite.Bool(v.record.Raw("is_literal"))) {
				needs = true
			}
		}
		return err
	})
	return needs, err
}

// variable is an environment variable of a database with its resolved value.
type variable struct {
	record *apiwrite.Record
	key    string
	stored string // Without the shared variables.
	value  string
	null   bool
	exact  bool // useExactEscaping()
}

func (db *Database) variables(u *apiwrite.Unit) ([]variable, error) {
	owner, err := envvars.OwnerOf(u, db.Record)
	if err != nil {
		return nil, err
	}
	records, err := owner.List(false)
	if err != nil {
		return nil, err
	}
	list := make([]variable, len(records))
	for i, record := range records {
		if list[i], err = resolve(u, owner, record); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func resolve(u *apiwrite.Unit, owner *envvars.Owner, record *apiwrite.Record) (variable, error) {
	v := variable{record: record, key: record.Text("key"), null: true}
	stored, err := envvars.Value(u, record)
	if err != nil {
		return v, err
	}
	value, err := owner.Resolve(stored, nil, envvars.Everything)
	if err != nil {
		return v, err
	}
	if value != nil {
		v.stored, v.value, v.null = *stored, *value, false
	}
	v.exact, err = owner.UsesExactEscaping(record)
	return v, err
}

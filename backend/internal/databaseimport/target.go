package databaseimport

import (
	"database/sql"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/databaseops"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// databaseFile is StandaloneSqlite::DATABASES_PATTERN for one file.
var databaseFile = apiwrite.Regex(`/^[A-Za-z0-9][A-Za-z0-9._-]*$/`)

// SQLiteFiles is StandaloneSqlite::databaseFiles().
func SQLiteFiles(database *apiwrite.Record) []string {
	files := []string{}
	for file := range strings.SplitSeq(database.Text("sqlite_databases"), ",") {
		if file = strings.TrimSpace(file); databaseFile.Match(file) {
			files = append(files, file)
		}
	}
	return files
}

// Standalone is a standalone database as the target of an import.
func Standalone(u *apiwrite.Unit, database *apiwrite.Record) (Target, error) {
	target := Target{
		Database: database, Type: database.Model.Type, Kind: "standalone_database", Image: database.Text("image"),
		Swarm:     strings.HasSuffix(database.Text("destination_type"), `\SwarmDocker`),
		Container: database.UUID(), BackupName: database.UUID(),
	}
	if target.Type == "standalone_sqlite" {
		target.SQLiteFiles = SQLiteFiles(database)
	}
	id, err := databaseops.ServerID(u, database)
	if err != nil {
		return target, err
	}
	if target.Server, err = remote.LoadServer(u.Ctx, u.Tx, id); err != nil {
		return target, err
	}
	if !target.Swarm {
		target.Network, err = models.Value[models.StandaloneDocker, string](u.Ctx, "network", "id=$1", database.Raw("destination_id"))
	}
	return target, err
}

// OfService is a database of a service as the target of an import.
func OfService(u *apiwrite.Unit, database *apiwrite.Record, service *models.Service) (Target, error) {
	name := database.Text("name") + "-" + service.UUID
	target := Target{
		Database: database, Type: database.Text("custom_type"), Kind: "service_database", Image: database.Text("image"),
		Swarm: phpvalue.OrEmpty(service.DestinationType) == `App\Models\SwarmDocker`, Container: name, Network: "coolify", BackupName: name,
	}
	if php.Blank(database.Raw("custom_type")) {
		target.Type = compose.DatabaseTypeOfImage(target.Image)
	}
	var err error
	if target.Server, err = remote.LoadServer(u.Ctx, u.Tx, apiwrite.Int(service.ServerID)); err != nil {
		return target, err
	}
	if !target.Swarm {
		err = u.Tx.QueryRowContext(u.Ctx, "SELECT network FROM standalone_dockers WHERE id=$1", service.DestinationID).Scan(&target.Network)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return target, err
}

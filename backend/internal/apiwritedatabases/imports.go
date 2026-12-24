package apiwritedatabases

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/databaseops"
	"app/internal/remote"
)

// databaseFile is StandaloneSqlite::DATABASES_PATTERN for one file.
var databaseFile = apiwrite.Regex(`/^[A-Za-z0-9][A-Za-z0-9._-]*$/`)

// Import is create_import(). The database comes from the route only.
func Import(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, err := c.Find("database", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", database); err != nil {
		return nil, err
	}
	target := databaseimport.Target{
		Database: database.Record, Type: database.Model.Type, Kind: "standalone_database", Image: database.Text("image"),
		Swarm:     strings.HasSuffix(database.Text("destination_type"), `\SwarmDocker`),
		Container: database.UUID(), BackupName: database.UUID(),
	}
	id, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	if target.Server, err = remote.LoadServer(c.Ctx, c.Tx, id); err != nil {
		return nil, err
	}
	if !target.Swarm {
		if err := c.Tx.QueryRowContext(c.Ctx, "SELECT network FROM standalone_dockers WHERE id=$1", database.Raw("destination_id")).Scan(&target.Network); err != nil {
			return nil, err
		}
	}
	if target.Type == "standalone_sqlite" {
		for file := range strings.SplitSeq(database.Text("sqlite_databases"), ",") {
			if file = strings.TrimSpace(file); databaseFile.Match(file) {
				target.SQLiteFiles = append(target.SQLiteFiles, file)
			}
		}
	}
	return databaseimport.Start(c, target, "/api/v1/databases/"+c.Param("uuid")+"/imports/")
}

// UploadImport is upload_import().
func UploadImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, err := c.Find("database", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("uploadBackup", database); err != nil {
		return nil, err
	}
	return databaseimport.Upload(c, database.Record)
}

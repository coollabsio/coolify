package apiwriteservices

import (
	"database/sql"
	"errors"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/databaseimport"
	"app/internal/remote"
)

// Import restores a backup into a database of a service.
func Import(c *apiwrite.Call) (*apiwrite.Response, error) {
	// This controller has one message for a missing service and a missing database.
	if _, err := c.Find("service", c.Param("uuid")); apiwrite.IsNotFound(err) {
		return nil, apiwrite.NotFound(Database.label)
	}
	part, err := Database.find(c, "update")
	if err != nil {
		return nil, err
	}
	name := part.Text("name") + "-" + part.service.UUID()
	target := databaseimport.Target{
		Database: part.Record, Type: part.Text("custom_type"), Kind: "service_database", Image: part.Text("image"),
		Swarm: part.service.Text("destination_type") == `App\Models\SwarmDocker`, Container: name, Network: "coolify", BackupName: name,
	}
	if php.Blank(part.Raw("custom_type")) {
		target.Type = compose.DatabaseTypeOfImage(target.Image)
	}
	if target.Server, err = remote.LoadServer(c.Ctx, c.Tx, apiwrite.Int(part.service.Raw("server_id"))); err != nil {
		return nil, err
	}
	if !target.Swarm {
		err := c.Tx.QueryRowContext(c.Ctx, "SELECT network FROM standalone_dockers WHERE id=$1", part.service.Raw("destination_id")).Scan(&target.Network)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return databaseimport.Start(c, target, "/api/v1/services/"+c.Param("uuid")+"/databases/"+part.UUID()+"/imports/")
}

// UploadImport is upload_import() of a database of a service.
func UploadImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	if _, err := c.Find("service", c.Param("uuid")); apiwrite.IsNotFound(err) {
		return nil, apiwrite.NotFound(Database.label)
	}
	part, err := Database.find(c, "uploadBackup")
	if err != nil {
		return nil, err
	}
	return databaseimport.Upload(c, part.Record)
}

package apiwritedatabases

import (
	"app/internal/apiwrite"
	"app/internal/databaseimport"
)

// Import is create_import(). The database comes from the route only.
func Import(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, err := c.Find("database", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", database); err != nil {
		return nil, err
	}
	target, err := databaseimport.Standalone(c.Unit, database.Record)
	if err != nil {
		return nil, err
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

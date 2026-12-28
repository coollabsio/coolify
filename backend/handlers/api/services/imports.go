package services

import (
	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/models"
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
	service, err := models.Of[models.Service](part.service.Record)
	if err != nil {
		return nil, err
	}
	target, err := databaseimport.OfService(c.Unit, part.Record, service)
	if err != nil {
		return nil, err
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

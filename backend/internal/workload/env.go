package workload

import (
	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/models"
)

// Variables is the owner of the environment variables of an application. It checks references to shared variables.
func Variables(u *apiwrite.Unit, workload *models.NodeWorkload) (*envvars.Owner, error) {
	record, err := models.Record(u.Ctx, workload)
	if err != nil {
		return nil, err
	}
	return envvars.OwnerOf(u, record)
}

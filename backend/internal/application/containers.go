package application

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/models"
)

// ServerOf is $application->destination->server. It is nil when it is gone.
func ServerOf(u *apiwrite.Unit, app *models.Application) (*stopping.Server, error) {
	id, err := u.LiveDestinationServer(phpvalue.OrEmpty(app.DestinationType), app.DestinationID)
	if err != nil || id == nil {
		return nil, err
	}
	return stopping.LoadServer(u.Ctx, u.DB, *id, false)
}

// ContainersOf is getCurrentApplicationContainerStatus(). Commit the rows first.
func ContainersOf(u *apiwrite.Unit, server *stopping.Server, app *models.Application, pullRequest int64) ([]stopping.Container, error) {
	return stopping.Deps{Env: &serverstate.Env{Remote: u.Remote}}.ApplicationContainers(u.Ctx, server, app.UUID, pullRequest, false)
}

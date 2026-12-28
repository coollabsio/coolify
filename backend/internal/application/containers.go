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
	table := "standalone_dockers"
	if phpvalue.OrEmpty(app.DestinationType) == `App\Models\SwarmDocker` {
		table = "swarm_dockers"
	}
	id := int64(-1)
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE((SELECT server_id FROM "+table+" WHERE id=$1),-1)", app.DestinationID).Scan(&id); err != nil {
		return nil, err
	}
	return stopping.LoadServer(u.Ctx, u.DB, id, false)
}

// ContainersOf is getCurrentApplicationContainerStatus(). Commit the rows first.
func ContainersOf(u *apiwrite.Unit, server *stopping.Server, app *models.Application, pullRequest int64) ([]stopping.Container, error) {
	return stopping.Deps{Env: &serverstate.Env{Remote: u.Remote}}.ApplicationContainers(u.Ctx, server, app.UUID, pullRequest, false)
}

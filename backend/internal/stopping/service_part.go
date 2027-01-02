package stopping

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"app/internal/remote"
	"app/internal/sqltext"
)

// ServicePart is a ServiceApplication or a ServiceDatabase.
type ServicePart struct {
	Class, Table string
	ID           int64
	Name         string
	ServiceID    sql.NullInt64 // Null without a service, or with one in the trash.
}

// ErrNoPart means that the part no longer exists.
var ErrNoPart = errors.New("the part of the service no longer exists")

// LoadServicePart reads a part by the class name of a job argument. It also finds a part in the trash.
func LoadServicePart(ctx context.Context, db *sqltext.DB, model string, id int64) (*ServicePart, error) {
	p := &ServicePart{ID: id}
	switch model {
	case "ServiceApplication":
		p.Class, p.Table = `App\Models\ServiceApplication`, "service_applications"
	case "ServiceDatabase":
		p.Class, p.Table = `App\Models\ServiceDatabase`, "service_databases"
	default:
		return nil, fmt.Errorf("%q is not a part of a service", model)
	}
	err := db.QueryRowContext(ctx, "SELECT p.name, s.id FROM "+sqltext.Name(p.Table)+" p LEFT JOIN services s ON s.id=p.service_id AND s.deleted_at IS NULL WHERE p.id=$1", id).Scan(&p.Name, &p.ServiceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoPart
	}
	return p, err
}

// ExpectStopOf keeps the "resource stopped" notification of a part away for the default stop time.
func (d Deps) ExpectStopOf(ctx context.Context, p *ServicePart) error {
	return d.expectStop(ctx, p.Class, p.ID, stopTimeout)
}

// ServicePart is StopServiceApplication. service is the service of the part.
func (d Deps) ServicePart(ctx context.Context, service *Resource, p *ServicePart, resetRestartCount, removeContainer bool) error {
	if service.Server == nil {
		return ErrNoServer
	}
	if err := d.ExpectStopOf(ctx, p); err != nil {
		return err
	}
	command := "docker stop "
	if removeContainer {
		command = "docker rm -f "
	}
	container := remote.Quote(p.Name + "-" + service.UUID)
	if _, err := d.Remote.Run(ctx, service.Server.Server.Server, []string{command + container}, remote.Opts{IgnoreErrors: removeContainer}); err != nil {
		return err
	}
	if err := d.markExited(ctx, sqltext.Name(p.Table), "id=$2", p.ID); err != nil {
		return err
	}
	if resetRestartCount && p.Table == "service_applications" {
		if err := d.resetRestarts(ctx, sqltext.Name(p.Table), "id=$2", true, p.ID); err != nil {
			return err
		}
	}
	d.statusChanged(ctx, service.TeamID)
	return nil
}

// RestartServicePart is RestartServiceApplication.
func (d Deps) RestartServicePart(ctx context.Context, service *Resource, p *ServicePart) error {
	if service.Server == nil {
		return ErrNoServer
	}
	if err := d.ExpectStopOf(ctx, p); err != nil {
		return err
	}
	return d.run(ctx, service.Server, "docker restart "+remote.Quote(p.Name+"-"+service.UUID))
}

// ServiceStopCommands is StopService::stopContainersCommands(): it stops and removes the containers in one script.
func ServiceStopCommands(containers []string, dockerVersion string) []string {
	list := remote.QuoteAll(containers)
	return []string{StopCommand(serviceStopTimeout(len(containers)), list, dockerVersion), "docker rm -f " + list}
}

// serviceStopTimeout is StopService::stopTimeoutSeconds(). Docker stops the containers in parallel.
func serviceStopTimeout(containers int) int {
	if containers > 5 {
		return 10
	}
	return stopTimeout
}

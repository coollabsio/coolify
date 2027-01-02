// Package lifecycle starts, stops and restarts applications, databases and services for the API, the pages and MCP. It
// holds the rules. The callers check the permissions, choose the answer and write the audit event. The start of an
// application is deployqueue.Queue.
package lifecycle

import (
	"errors"
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/resourcestatus"
	"app/internal/secretmanager"
	"app/internal/services"
	"app/internal/stopping"
	"app/models"
)

// Reason tells why an operation did not start.
type Reason int

const (
	Already Reason = iota // The resource already has the state.
	Busy                  // Another start, restart or import runs.
	Blocked               // The configuration does not allow a start.
)

// Refusal is an operation that did not start. A caller that answers it must still commit, because the check can mark an old
// activity as failed.
type Refusal struct {
	Reason  Reason
	Message string
}

func (r *Refusal) Error() string { return r.Message }

// StopOptions are the choices of the caller.
type StopOptions struct {
	DockerCleanup bool
	// Always also stops a resource that is stopped already. The pages remove its remaining containers this way.
	Always bool
}

func stopped(status string) bool {
	return strings.Contains(status, "stopped") || strings.Contains(status, "exited")
}

// StopApplication queues the stop of the containers. It has no check of the status, because a stop also ends a crash loop.
func StopApplication(u *apiwrite.Unit, app *models.Application, dockerCleanup bool) {
	u.Dispatch(handoff.Job{Class: `App\Actions\Application\StopApplication`, Args: handoff.Args{
		"application": handoff.Model("Application", app.ID), "previewDeployments": false, "dockerCleanup": dockerCleanup}})
}

// StartDatabase queues the start of a database that does not run.
func StartDatabase(u *apiwrite.Unit, database *apiwrite.Record) error {
	if strings.Contains(database.Text("status"), "running") {
		return &Refusal{Already, "Database is already running."}
	}
	return DeployDatabase(u, database)
}

// DeployDatabase queues a start also when the database runs.
func DeployDatabase(u *apiwrite.Unit, database *apiwrite.Record) error {
	return queueDatabase(u, database, `App\Actions\Database\StartDatabase`)
}

func RestartDatabase(u *apiwrite.Unit, database *apiwrite.Record) error {
	return queueDatabase(u, database, restartDatabase)
}

const restartDatabase = `App\Actions\Database\RestartDatabase`

func queueDatabase(u *apiwrite.Unit, database *apiwrite.Record, class string) error {
	token, err := ReserveDatabase(u, database)
	if err == nil {
		databaseops.DispatchReserved(u, class, database, token)
	}
	return err
}

// ReserveDatabase checks that a start can work and reserves the database for it. RestartReserved uses the token.
func ReserveDatabase(u *apiwrite.Unit, database *apiwrite.Record) (token string, err error) {
	reason, err := databaseops.PrerequisiteError(u, database)
	if err != nil {
		return "", err
	}
	if reason != "" {
		return "", &Refusal{Blocked, reason}
	}
	if token, err = databaseops.Reserve(u, database.UUID()); err == nil && token == "" {
		err = &Refusal{Busy, databaseops.InProgress}
	}
	return token, err
}

// RestartReserved queues a restart with the token of ReserveDatabase.
func RestartReserved(u *apiwrite.Unit, database *apiwrite.Record, token string) {
	databaseops.DispatchReserved(u, restartDatabase, database, token)
}

func StopDatabase(u *apiwrite.Unit, database *apiwrite.Record, o StopOptions) error {
	if !o.Always && stopped(database.Text("status")) {
		return &Refusal{Already, "Database is already stopped."}
	}
	u.Dispatch(handoff.Job{Class: `App\Actions\Database\StopDatabase`, Args: handoff.Args{"database": database.Ref(), "dockerCleanup": o.DockerCleanup}})
	return nil
}

// StartService pulls the images and starts a service that does not run. It returns the ID of the activity.
func StartService(c *apiwrite.Call, service *models.Service) (int64, error) {
	status, err := ServiceStatus(c.Unit, service)
	if err != nil {
		return 0, err
	}
	if strings.Contains(status, "running") {
		return 0, &Refusal{Already, "Service is already running."}
	}
	return DeployService(c, service, services.Options{Pull: true})
}

func RestartService(c *apiwrite.Call, service *models.Service, pull bool) (int64, error) {
	return DeployService(c, service, services.Options{Pull: pull, StopFirst: true})
}

// QueueServiceStart checks that a service can start, and queues StartService, as MCP does.
func QueueServiceStart(u *apiwrite.Unit, service *models.Service) error {
	status, err := ServiceStatus(u, service)
	if err != nil {
		return err
	}
	if strings.Contains(status, "running") {
		return &Refusal{Already, "Service is already running."}
	}
	return queueService(u, service, `App\Actions\Service\StartService`, true)
}

// QueueServiceRestart queues RestartService, as MCP does.
func QueueServiceRestart(u *apiwrite.Unit, service *models.Service) error {
	return queueService(u, service, `App\Actions\Service\RestartService`, false)
}

func queueService(u *apiwrite.Unit, service *models.Service, class string, pull bool) error {
	running, err := databaseops.LatestRunning(u, service.UUID)
	if err != nil {
		return err
	}
	if running {
		return &Refusal{Busy, services.InProgress}
	}
	u.Dispatch(handoff.Job{Class: class, Args: handoff.Args{
		"service": handoff.Model("Service", service.ID), "pullLatestImages": pull}})
	return nil
}

// DeployService starts a service also when it runs.
func DeployService(c *apiwrite.Call, service *models.Service, o services.Options) (int64, error) {
	id, err := services.Start(c, service, o)
	if errors.Is(err, services.ErrInProgress) {
		err = &Refusal{Busy, services.InProgress}
	}
	return id, err
}

func StopService(u *apiwrite.Unit, service *models.Service, o StopOptions) error {
	if !o.Always {
		status, err := ServiceStatus(u, service)
		if err != nil {
			return err
		}
		if stopped(status) {
			return &Refusal{Already, "Service is already stopped."}
		}
	}
	u.Dispatch(handoff.Job{Class: `App\Actions\Service\StopService`, Args: handoff.Args{
		"service": handoff.Model("Service", service.ID), "deleteConnectedNetworks": false, "dockerCleanup": o.DockerCleanup}})
	return nil
}

// ServiceStatus is $service->status: the combined status of its containers.
func ServiceStatus(u *apiwrite.Unit, service *models.Service) (string, error) {
	if running, err := databaseops.LatestRunning(u, service.UUID); err != nil || running {
		return "starting:unhealthy", err
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT status||CASE WHEN exclude_from_status THEN ':excluded' ELSE '' END FROM (
 SELECT 1 pos,id,status,exclude_from_status FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose
 UNION ALL SELECT 2,id,status,exclude_from_status FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose) parts ORDER BY pos,id`, service.ID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	parts := []string{}
	for rows.Next() {
		var part string
		if err := rows.Scan(&part); err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	return resourcestatus.ServiceStatus(parts), rows.Err()
}

// ServerFailure is the 502 of the API when the server does not answer or a command on it failed. Other errors stay.
func ServerFailure(err error) error {
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return apiwrite.FailMessage(http.StatusBadGateway, failed.Message)
	}
	return err
}

// Message is the text of an error that the user can solve, for example in the Compose file, the secret manager or on the server.
func Message(err error) (text string, ok bool) {
	if failed, ok := errors.AsType[*compose.Error](err); ok {
		return failed.Message, true
	}
	if secret, ok := errors.AsType[*secretmanager.Error](err); ok {
		return secret.Message, true
	}
	if command, ok := errors.AsType[*remote.Error](err); ok {
		return command.Message, true
	}
	if errors.Is(err, stopping.ErrNoServer) {
		return err.Error(), true
	}
	return "", false
}

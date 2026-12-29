// Package additionalservers attaches more servers to an application and detaches them, for the API and the pages. It holds the
// rules. The callers check the permissions on the application and the server, choose the answer and write the audit event.
package additionalservers

import (
	"log"
	"slices"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/models"
)

// Refusal is the reason why a server cannot be attached.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// ErrAttached refuses a network that the application already uses as an additional one.
const ErrAttached = Refusal("Destination is already attached.")

// Unavailable is Application::additionalServersUnavailableReason() without a server, "" without a reason.
func Unavailable(u *apiwrite.Unit, app *models.Application) (string, error) {
	switch {
	case phpvalue.OrEmpty(app.DestinationType) == apiwrite.ModelOf("swarm_docker").Class:
		return "Applications on Docker Swarm cannot use multiple servers.", nil
	case app.BuildPack == "dockercompose":
		return "Docker Compose applications cannot use multiple servers.", nil
	}
	found, err := models.Exists[models.LocalPersistentVolume](u.Ctx, "resource_id=$1 AND resource_type=$2", app.ID, apiwrite.ModelOf("application").Class)
	switch {
	case err != nil:
		return "", err
	case found:
		return "Applications with persistent storage cannot use multiple servers because volumes are not shared between servers.", nil
	case app.Replicas > 1:
		return "Replicas run on one server. Set the replicas to 1 to use multiple servers.", nil
	}
	return "", nil
}

// proxyMismatch is Application::proxyMismatchReason(), "" without a reason.
func proxyMismatch(primary string, other *models.Server) string {
	routing, own := []string{"TRAEFIK", "CADDY"}, servers.ProxyType(other)
	if primary == own || !slices.Contains(routing, primary) || !slices.Contains(routing, own) {
		return ""
	}
	return "The primary server uses " + primary + " and " + other.Name + " uses " + own + ". All servers of an application must use the same proxy, because they share the same proxy labels."
}

// Attach adds a server with one of its networks. Its error is a Refusal when the application cannot use them.
func Attach(u *apiwrite.Unit, user *access.Principal, app *models.Application, network *models.StandaloneDocker, server *models.Server) error {
	if apiwrite.Int(phpvalue.Nullable(app.DestinationID)) == network.ID && phpvalue.OrEmpty(app.DestinationType) == apiwrite.ModelOf("standalone_docker").Class {
		return Refusal("Destination is already the primary destination.")
	}
	if found, err := u.Exists("additional_destinations WHERE application_id=$1 AND standalone_docker_id=$2", app.ID, network.ID); err != nil {
		return err
	} else if found {
		return ErrAttached
	}
	primary, err := application.ServerOf(u, app)
	if err != nil {
		return err
	}
	if primary != nil && primary.ID == server.ID {
		return Refusal("Cannot attach a destination on the same server as the primary destination.")
	}
	if found, err := u.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2", app.ID, server.ID); err != nil {
		return err
	} else if found {
		return Refusal("A destination on this server is already attached.")
	}
	reason, err := Unavailable(u, app)
	if err != nil {
		return err
	}
	if reason == "" && primary != nil {
		reason = proxyMismatch(primary.ProxyType(), server)
	}
	if reason != "" {
		return Refusal(reason)
	}
	before, err := deployqueue.BuildPlanOf(u, app)
	if err != nil {
		return err
	}
	after := before
	after.Servers = append(slices.Clone(before.Servers), server.ID)
	if err := deployqueue.AuthorizeBuildPlan(u, user, app.EnvironmentID, before, after); err != nil {
		return err
	}
	return Insert(u, app, network.ID, server.ID)
}

// Insert stores an additional network without checks.
func Insert(u *apiwrite.Unit, app *models.Application, network, server int64) error {
	_, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO additional_destinations (application_id,standalone_docker_id,server_id) VALUES ($1,$2,$3)", app.ID, network, server)
	return err
}

// Stop is StopApplicationOneServer: it stops the containers of the application on one of its servers. It commits the unit.
func Stop(u *apiwrite.Unit, env *serverstate.Env, app *models.Application, server int64) error {
	if err := u.Commit(); err != nil {
		return err
	}
	return stopping.Deps{Env: env}.ApplicationOnServer(u.Ctx, app.ID, server)
}

const detached = "Deployment cancelled, because the server was removed from the application."

// Detach cancels the deployments of the application on an additional server, stops its containers there and removes the server
// from the application. source is "api" or "ui", for the audit events of the deployments. After a failed stop the server
// stays. A server that does not respond is removed too, and then responds is false: its containers can still run.
func Detach(u *apiwrite.Unit, env *serverstate.Env, source string, team int64, app *models.Application, network, server int64) (responds bool, err error) {
	state, err := serverstate.Load(u.Ctx, u.Tx, server)
	if err != nil {
		return false, err
	}
	responds = state != nil && env.Functional(state)
	used, err := usedOtherwise(u, app, network, server)
	if err != nil {
		return false, err
	}
	cancelled, err := deployqueue.CancelOn(u, app, team, network, server, source, detached)
	if err != nil {
		return responds, err
	}
	if responds && !used {
		if err := Stop(u, env, app, server); err != nil {
			return true, err
		}
	}
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", app.ID, server, network); err != nil {
		return responds, err
	}
	u.Dispatch(handoff.Job{Class: `App\Events\ApplicationStatusChanged`, Args: handoff.Args{"teamId": team}})
	if err := u.Commit(); err != nil {
		return responds, err
	}
	// A deployment can start between the first cancel and the removal, and a cancelled one can still have started a container.
	// The worker removes a container that starts after this.
	late, err := deployqueue.CancelOn(u, app, team, network, server, source, detached)
	if err != nil {
		return responds, err
	}
	if responds && !used && (cancelled || late) {
		if err := Stop(u, env, app, server); err != nil {
			log.Printf("cannot stop the containers of application %d on the removed server %d", app.ID, server)
			return false, u.Restart()
		}
	}
	return responds || used, nil
}

// usedOtherwise tells whether the application also runs on the server with another network, so its containers must stay.
func usedOtherwise(u *apiwrite.Unit, app *models.Application, network, server int64) (bool, error) {
	primary, err := application.ServerOf(u, app)
	if err != nil || primary != nil && primary.ID == server {
		return err == nil, err
	}
	return u.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id<>$3", app.ID, server, network)
}

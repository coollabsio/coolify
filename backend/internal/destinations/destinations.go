// Package destinations has the parts of App\Actions\Destination that the API and the web pages share.
package destinations

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
)

// NetworkRules are CreateDockerDestination::NETWORK_RULES.
var NetworkRules = []any{"required", "string", "max:255", "regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/"}

// Attached is $destination->attachedTo(). It also counts the applications that use the destination as an additional one.
func Attached(u *apiwrite.Unit, destination *apiwrite.Record) (bool, error) {
	parts := []sqltext.SQL{}
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		parts = append(parts, "SELECT 1 FROM "+sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE destination_type=$1 AND destination_id=$2 AND deleted_at IS NULL")
	}
	if destination.Model.Type == "standalone_docker" {
		parts = append(parts, "SELECT 1 FROM additional_destinations d JOIN applications a ON a.id=d.application_id WHERE d.standalone_docker_id=$2 AND a.deleted_at IS NULL")
	}
	return u.Exists("("+sqltext.Join(parts, " UNION ALL ")+") r", destination.Model.Class, destination.ID())
}

// ErrAttached is the answer for a destination that still has resources.
var ErrAttached = errors.New("You must delete all resources before deleting this destination.")

// Delete deletes a destination without resources. The network of a standalone destination goes away from its server first, and
// for that it commits the unit.
func Delete(u *apiwrite.Unit, destination *apiwrite.Record) error {
	attached, err := Attached(u, destination)
	if err != nil {
		return err
	}
	if attached {
		return ErrAttached
	}
	if destination.Model.Type == "standalone_docker" {
		server, err := remote.LoadServer(u.Ctx, u.Tx, apiwrite.Int(destination.Raw("server_id")))
		if err != nil {
			return err
		}
		// No row stays locked during the SSH commands.
		if err := u.Commit(); err != nil {
			return err
		}
		if err := removeNetwork(u.Ctx, u.Remote, server, destination.Text("network")); err != nil {
			return err
		}
	}
	return u.Delete(destination)
}

// removeNetwork is RemoveStandaloneDockerNetwork: it takes the network of a destination away from its server.
func removeNetwork(ctx context.Context, runner *remote.Runner, server *remote.Server, network string) error {
	quoted := remote.Quote(network)
	_, _ = runner.Run(ctx, server, []string{"docker network disconnect " + quoted + " coolify-proxy"}, remote.Opts{IgnoreErrors: true})
	// Docker 28 and later print "exit status 1" on a second line.
	_, err := runner.Run(ctx, server, []string{stopping.IgnoringError("docker network rm "+quoted, "network .* not found|^exit status 1$")}, remote.Opts{})
	return err
}

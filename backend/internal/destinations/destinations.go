// Package destinations has the parts of App\Actions\Destination that the API and the web pages share.
package destinations

import (
	"context"
	"strings"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/stopping"
)

// NetworkRules are CreateDockerDestination::NETWORK_RULES.
var NetworkRules = []any{"required", "string", "max:255", "regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/"}

// Attached is $destination->attachedTo().
func Attached(u *apiwrite.Unit, destination *apiwrite.Record) (bool, error) {
	parts := []string{}
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		parts = append(parts, "SELECT 1 FROM "+apiwrite.ModelOf(kind).Table+" WHERE destination_type=$1 AND destination_id=$2 AND deleted_at IS NULL")
	}
	return u.Exists("("+strings.Join(parts, " UNION ALL ")+") r", destination.Model.Class, destination.ID())
}

// RemoveNetwork is RemoveStandaloneDockerNetwork: it takes the network of a destination away from its server.
func RemoveNetwork(ctx context.Context, runner *remote.Runner, server *remote.Server, network string) error {
	quoted := remote.Quote(network)
	_, _ = runner.Run(ctx, server, []string{"docker network disconnect " + quoted + " coolify-proxy"}, remote.Opts{IgnoreErrors: true})
	_, err := runner.Run(ctx, server, []string{stopping.IgnoringError("docker network rm "+quoted, "network .* not found")}, remote.Opts{})
	return err
}

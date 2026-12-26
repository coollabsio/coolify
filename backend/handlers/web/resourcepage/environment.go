package resourcepage

import (
	"cmp"
	"errors"
	"os"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/serverstate"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webplace"
)

// Environment is webaction.Environment with the time zone of the application. The shared code opens its own transactions, so
// commit first.
func Environment(c *webauth.Context) (*serverstate.Env, error) {
	env, err := webaction.Environment(c)
	if err == nil {
		env.Now = c.App.Now
	}
	return env, err
}

// RootDirectory is the directory of the PHP application.
func RootDirectory() string { return cmp.Or(os.Getenv("COOLIFY_ROOT"), "..") }

// ErrServerGone gives a 500, as the missing record does in PHP.
var ErrServerGone = errors.New("the server of the resource is gone")

func PrimaryNetwork(p *resources.Page) (network, server *apiwrite.Record, err error) {
	kind := "standalone_docker"
	if p.Record.Text("destination_type") == apiwrite.ModelOf("swarm_docker").Class {
		kind = "swarm_docker"
	}
	if network, err = webplace.First(p.Unit, kind, "id", "id=$1", p.Record.Raw("destination_id")); err != nil {
		return nil, nil, err
	}
	if network != nil {
		server, err = webplace.First(p.Unit, "server", "id", "id=$1", network.Raw("server_id"))
	}
	if err == nil && server == nil {
		err = ErrServerGone
	}
	return network, server, err
}

// RefreshPrimary is refreshServers(): it reads the containers of the primary server.
func RefreshPrimary(p *resources.Page, env *serverstate.Env) error {
	_, primary, err := PrimaryNetwork(p)
	if err != nil {
		return err
	}
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	server, err := serverstate.Load(p, env.DB, primary.ID())
	if err != nil || server == nil || !env.Functional(server) {
		return err
	}
	return containerstatus.Update(p, env, server, nil)
}

func CallOf(p *resources.Page) *apiwrite.Call {
	return &apiwrite.Call{Unit: p.Unit, R: p.R, P: *p.Unit.Principal()}
}

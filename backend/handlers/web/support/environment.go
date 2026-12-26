package support

import (
	"cmp"
	"errors"
	"os"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

// Environment gives the shared server code the connections of the request. That code opens its own transactions, so commit
// first.
func Environment(c *webauth.Context) (*serverstate.Env, error) {
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("webdeployments: no Redis cache")
	}
	return &serverstate.Env{DB: c.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: c.App.Now, Cloud: service.Cloud,
		Version: c.App.Version, Root: RootDirectory(), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// RootDirectory is the directory of the PHP application.
func RootDirectory() string { return cmp.Or(os.Getenv("COOLIFY_ROOT"), "..") }

// ErrServerGone gives a 500, as the missing record does in PHP.
var ErrServerGone = errors.New("the server of the resource is gone")

func PrimaryNetwork(p *webresource.Page) (network, server *apiwrite.Record, err error) {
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
func RefreshPrimary(p *webresource.Page, env *serverstate.Env) error {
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

func CallOf(p *webresource.Page) *apiwrite.Call {
	return &apiwrite.Call{Unit: p.Unit, R: p.R, P: *p.Unit.Principal()}
}

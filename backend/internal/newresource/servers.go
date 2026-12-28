package newresource

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// PlaceableServer is a server of the team where the user can place resources, or nil.
func PlaceableServer(c *webauth.Context, u *apiwrite.Unit, id int64) (*models.Server, error) {
	server, err := models.FirstOwned[models.Server](u.Ctx, c.Team.ID, "id", "id=$2", id)
	if err != nil || server == nil {
		return nil, err
	}
	if allowed, err := canPlace(c, u, server); !allowed {
		return nil, err
	}
	return server, nil
}

func canPlace(c *webauth.Context, u *apiwrite.Unit, server *models.Server) (bool, error) {
	err := cloneresource.AuthorizePlacement(Call(c, u), server)
	if apiwrite.IsDenied(err) {
		return false, nil
	}
	return err == nil, err
}

// Call is the call of the user in the current team, for the policies of the API.
func Call(c *webauth.Context, u *apiwrite.Unit) *apiwrite.Call {
	return &apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}
}

// PlaceableServers are the servers of the current team where the user can place resources, by ID.
func PlaceableServers(c *webauth.Context, u *apiwrite.Unit) ([]*models.Server, error) {
	servers, err := models.ListOwned[models.Server](u.Ctx, c.Team.ID, "id", "true")
	if err != nil {
		return nil, err
	}
	out := []*models.Server{}
	for _, server := range servers {
		settings, err := models.SettingsOf(u.Ctx, server.ID)
		if err != nil {
			return nil, err
		}
		if settings == nil || settings.EffectiveRole() == "build" {
			continue
		}
		allowed, err := canPlace(c, u, server)
		if err != nil {
			return nil, err
		}
		if allowed {
			out = append(out, server)
		}
	}
	return out, nil
}

// Networks are the destinations of a server.
func Networks(u *apiwrite.Unit, server int64) ([]*apiwrite.Record, error) {
	networks, err := u.List("standalone_docker", "id", "server_id=$1", server)
	if err != nil {
		return nil, err
	}
	swarms, err := u.List("swarm_docker", "id", "server_id=$1", server)
	return append(networks, swarms...), err
}

type Server struct {
	*models.Server
	settings *models.ServerSetting
}

func (s Server) Swarm() bool { return s.settings.IsSwarmManager || s.settings.IsSwarmWorker }

// UsableServers are Server::isUsable() where the user can place resources, and Server::isUsableBuildServer(), by name.
func UsableServers(c *webauth.Context, u *apiwrite.Unit) (servers, builders []Server, err error) {
	list, err := models.ListOwned[models.Server](u.Ctx, c.Team.ID, "id", "true")
	if err != nil {
		return nil, nil, err
	}
	for _, row := range list {
		settings, err := models.SettingsOf(u.Ctx, row.ID)
		if err != nil {
			return nil, nil, err
		}
		if settings == nil || !settings.IsReachable || !settings.IsUsable || settings.IsSwarmWorker || settings.ForceDisabled {
			continue
		}
		server := Server{row, settings}
		if settings.EffectiveRole() == "build" {
			builders = append(builders, server)
			continue
		}
		allowed, err := canPlace(c, u, row)
		if err != nil {
			return nil, nil, err
		}
		if allowed {
			servers = append(servers, server)
		}
	}
	for _, list := range [][]Server{servers, builders} {
		slices.SortStableFunc(list, func(a, b Server) int { return phpvalue.Compare(a.Name, b.Name) })
	}
	return servers, builders, nil
}

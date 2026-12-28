package newresource

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// PlaceableServer is a server of the team where the user can place resources, or nil.
func PlaceableServer(c *webauth.Context, u *apiwrite.Unit, id int64) (*apiwrite.Record, error) {
	servers, err := models.ListOwnedRecords[models.Server](u, c.Team.ID, "id", "id=$2", id)
	if err != nil || len(servers) == 0 {
		return nil, err
	}
	if err := Call(c, u).Authorize("placeResource", &apiwrite.Resource{Record: servers[0]}); apiwrite.IsDenied(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return servers[0], nil
}

// Call is the call of the user in the current team, for the policies of the API.
func Call(c *webauth.Context, u *apiwrite.Unit) *apiwrite.Call {
	return &apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}
}

// PlaceableServers are the servers of the current team where the user can place resources, by ID.
func PlaceableServers(c *webauth.Context, u *apiwrite.Unit) ([]*apiwrite.Record, error) {
	servers, err := models.ListOwnedRecords[models.Server](u, c.Team.ID, "id", "true")
	if err != nil {
		return nil, err
	}
	out := []*apiwrite.Record{}
	for _, server := range servers {
		settings, err := models.SettingsOf(u.Ctx, server.ID())
		if err != nil {
			return nil, err
		}
		if settings == nil || settings.EffectiveRole() == "build" {
			continue
		}
		if err := Call(c, u).Authorize("placeResource", &apiwrite.Resource{Record: server}); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, server)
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
	Record   *apiwrite.Record
	settings *models.ServerSetting
}

func (s Server) Swarm() bool { return s.settings.IsSwarmManager || s.settings.IsSwarmWorker }

// UsableServers are Server::isUsable() where the user can place resources, and Server::isUsableBuildServer(), by name.
func UsableServers(c *webauth.Context, u *apiwrite.Unit) (servers, builders []Server, err error) {
	records, err := models.ListOwnedRecords[models.Server](u, c.Team.ID, "id", "true")
	if err != nil {
		return nil, nil, err
	}
	for _, record := range records {
		settings, err := models.SettingsOf(u.Ctx, record.ID())
		if err != nil {
			return nil, nil, err
		}
		if settings == nil || !settings.IsReachable || !settings.IsUsable || settings.IsSwarmWorker || settings.ForceDisabled {
			continue
		}
		server := Server{record, settings}
		if settings.EffectiveRole() == "build" {
			builders = append(builders, server)
			continue
		}
		if err := Call(c, u).Authorize("placeResource", &apiwrite.Resource{Record: record}); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		servers = append(servers, server)
	}
	for _, list := range [][]Server{servers, builders} {
		slices.SortStableFunc(list, func(a, b Server) int { return phpvalue.Compare(a.Record.Text("name"), b.Record.Text("name")) })
	}
	return servers, builders, nil
}

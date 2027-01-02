package services

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/models"
)

// place is where a new service goes.
type place struct {
	environment, server *apiwrite.Resource
	destination         *apiwrite.Record
}

func findPlace(c *apiwrite.Call, in apiwrite.Input) (p place, err error) {
	if apiwrite.Blank(in.Get("environment_uuid")) && apiwrite.Blank(in.Get("environment_name")) {
		return p, apiwrite.FailMessage(422, "You need to provide at least one of environment_name or environment_uuid.")
	}
	project, err := c.Find("project", in.Text("project_uuid"))
	if err != nil {
		return p, err
	}
	for _, by := range []sqltext.SQL{"name", "uuid"} {
		value := in.Get(string("environment_" + by))
		if value == nil || p.environment != nil {
			continue
		}
		rec, err := models.Load[models.Environment](c.Ctx, "project_id=$1 AND "+by+"=$2", project.ID(), apiwrite.String(value))
		if err != nil {
			return p, err
		}
		if rec != nil {
			// An environment outside the grants gives the same reply as a missing one.
			p.environment, _ = c.Find("environment", rec.UUID)
		}
	}
	if p.environment == nil {
		return p, apiwrite.NotFound("Environment")
	}
	if err := c.Authorize("update", p.environment); err != nil {
		return p, err
	}
	if p.server, err = c.Find("server", in.Text("server_uuid")); err != nil {
		return p, err
	}
	if err := c.Authorize("placeResource", p.server); err != nil {
		return p, err
	}
	settings, err := models.SettingsOf(c.Ctx, p.server.ID())
	if err != nil {
		return p, err
	}
	if settings != nil && settings.EffectiveRole() == "build" {
		return p, apiwrite.InvalidField("server_uuid", "The specified server is configured as a build server and cannot host resources.")
	}
	var destinations []*apiwrite.Record
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		list, err := c.List(kind, "id", "server_id=$1", p.server.ID())
		if err != nil {
			return p, err
		}
		destinations = append(destinations, list...)
	}
	switch {
	case len(destinations) == 0:
		return p, apiwrite.FailMessage(400, "Server has no destinations.")
	case len(destinations) == 1:
		p.destination = destinations[0]
		return p, nil
	case !in.Has("destination_uuid"):
		return p, apiwrite.FailMessage(400, "Server has multiple destinations and you do not set destination_uuid.")
	}
	i := slices.IndexFunc(destinations, func(d *apiwrite.Record) bool { return d.UUID() == in.Text("destination_uuid") })
	if i < 0 {
		return p, apiwrite.InvalidField("destination_uuid", "Provided destination_uuid does not belong to the specified server.")
	}
	p.destination = destinations[i]
	return p, nil
}

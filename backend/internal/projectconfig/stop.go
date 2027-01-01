package projectconfig

import (
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/stopping"
)

// stopOnOldDestination stops a resource on the destination that it left. A failed stop does not block the apply.
func (a *applier) stopOnOldDestination(m moved) error {
	server := apiwrite.Int(m.from.Raw("server_id"))
	if m.resource.Model.Type == "application" {
		if err := a.stops.ApplicationOnServer(a.Ctx, m.resource.ID(), server); err != nil {
			if a.Ctx.Err() != nil {
				return err
			}
			log.Printf("could not stop application %d on server %d, which it left: %v", m.resource.ID(), server, err)
		}
		return nil
	}
	on, err := stopping.LoadServer(a.Ctx, a.stops.DB, server, false)
	if err != nil {
		return err
	}
	if on == nil {
		return stopping.ErrNoServer
	}
	resource, err := stopping.LoadResource(a.Ctx, a.stops.DB, strings.TrimPrefix(m.resource.Model.Class, `App\Models\`), m.resource.ID(), on)
	if err != nil || resource == nil {
		return err
	}
	if m.resource.Model.Type == "service" {
		_, err := a.stops.Service(a.Ctx, resource, false, true)
		return err
	}
	options := stopping.DatabaseOptions{DockerCleanup: true}
	if m.resource.Model.Type == "standalone_clickhouse" {
		old := a.Replicate(m.resource)
		old.SetRaw("id", m.resource.ID())
		old.SetRaw("uuid", m.resource.UUID())
		old.SetRaw("destination_type", m.from.Model.Class)
		old.SetRaw("destination_id", m.from.ID())
		volume, err := databaseops.AnonymousDataVolume(a.Unit, old)
		if err != nil {
			return err
		}
		options.KeepContainer = volume != ""
	}
	_, err = a.stops.Database(a.Ctx, resource, options)
	return err
}

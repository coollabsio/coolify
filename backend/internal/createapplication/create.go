// Package createapplication creates applications for the pages and the API, and receives the archives of static sites.
package createapplication

import (
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/models"
)

// AuthorizeBuildPlan checks a new application on a server that only deploys. useBuildServers checks its setting.
func AuthorizeBuildPlan(c *apiwrite.Call, environment int64, pack, image string, server int64) error {
	return deployqueue.AuthorizeBuildPlan(c.Unit, &c.P, environment, deployqueue.BuildPlan{}, deployqueue.BuildPlan{Pack: pack, Image: image, Servers: []int64{server}})
}

func SaveSetting(c *apiwrite.Call, settings *apiwrite.Record, field string, value any) error {
	if err := settings.Set(field, value); err != nil {
		return err
	}
	return c.Save(settings)
}

func DNSOf(c *apiwrite.Call, app *apiwrite.Record) *dns.Resource {
	return dns.New(c.Unit).Resource(app, c.P.TeamID, c.P.Allows("write", "", "", ""))
}

// Place is where a page creates an application.
type Place struct {
	Environment, Server int64
	Destination         *apiwrite.Record
}

func (p Place) attributes() *apiwrite.Map {
	return apiwrite.M("environment_id", p.Environment, "destination_id", p.Destination.ID(), "destination_type", p.Destination.Model.Class)
}

// Persist is PersistNewApplication without its environment variables. rename gives the name for the uuid of the application;
// nil keeps the name of the attributes.
func Persist(c *apiwrite.Call, at Place, attributes *apiwrite.Map, static any, rename func(uuid string) (string, error)) (*apiwrite.Record, error) {
	app, err := create(c, at, attributes)
	if err != nil {
		return nil, err
	}
	if static != nil {
		settings, err := models.Load[models.ApplicationSetting](c.Ctx, "application_id=$1", app.ID())
		if err != nil {
			return nil, err
		}
		if err := models.Update(c.Ctx, settings, apiwrite.M("is_static", static)); err != nil {
			return nil, err
		}
	}
	// The services of a Compose file have their own domains.
	if app.Raw("build_pack") != "dockercompose" {
		server, err := application.LoadServer(c.Unit, at.Server)
		if err != nil {
			return nil, err
		}
		if err := app.Set("fqdn", server.GenerateURL(app.UUID())); err != nil {
			return nil, err
		}
	}
	if rename != nil {
		name, err := rename(app.UUID())
		if err != nil {
			return nil, err
		}
		if err := app.Set("name", name); err != nil {
			return nil, err
		}
	}
	if err := c.Save(app); err != nil {
		return nil, err
	}
	_, err = DNSOf(c, app).QueueAutomatic(nil)
	return app, err
}

func create(c *apiwrite.Call, at Place, attributes *apiwrite.Map) (*apiwrite.Record, error) {
	if err := AuthorizeBuildPlan(c, at.Environment, apiwrite.String(attributes.Get("build_pack")), apiwrite.String(attributes.Get("docker_registry_image_name")), at.Server); err != nil {
		return nil, err
	}
	place := at.attributes()
	for _, name := range place.Keys() {
		attributes.Set(name, place.Get(name))
	}
	return c.Create("application", attributes)
}

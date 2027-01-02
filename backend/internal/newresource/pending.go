// Package newresource finds the servers and networks for a new resource, and creates databases and services from templates.
package newresource

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/composestore"
	"app/internal/databases"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/places"
	"app/internal/services"
	"app/internal/webauth"
	"app/models"
)

const OneClick = "one-click-service-"

var ImageSteps = map[string]string{"postgresql": "select-postgresql-type", "redis": "select-redis-type"}

// Pending is what the page creates after one confirmation: a database, or a service from a template.
type Pending struct {
	kind     string
	template *composestore.Template // nil for a database
}

// PendingOf is CreatePendingResource::pendingType(). needsImage tells that the user has to select an image first.
func PendingOf(u *apiwrite.Unit, kind, image string) (p *Pending, needsImage bool, err error) {
	if databases.IsEngine(kind) {
		if ImageSteps[kind] != "" && !apiwrite.Bool(image) {
			return nil, true, nil
		}
		return &Pending{kind: kind}, false, nil
	}
	name, found := strings.CutPrefix(kind, OneClick)
	if !found {
		return nil, false, nil
	}
	template, err := composestore.FindTemplate(u, name)
	if err != nil || template == nil || apiwrite.Blank(template.Compose) {
		return nil, false, err
	}
	return &Pending{kind, template}, false, nil
}

// Create makes the resource and returns the address of its page.
func (n *Pending) Create(c *webauth.Context, u *apiwrite.Unit, p *places.Place, at *cloneresource.Destination, image string) (string, error) {
	if n.template == nil {
		if ImageSteps[n.kind] == "" {
			image = ""
		}
		database, err := databases.CreateWithImage(u, n.kind, p.Environment.ID, at.Record, image)
		if err != nil {
			return "", err
		}
		return c.RouteURL("project.database.configuration", append(p.Params(), "database_uuid", database.UUID())...), nil
	}
	return CreateService(c, u, p, services.NewService{Environment: p.Environment.ID, Server: at.Server.ID, Destination: at.Record, Compose: n.template.Compose, Template: n.template})
}

func CreateService(c *webauth.Context, u *apiwrite.Unit, p *places.Place, service services.NewService) (string, error) {
	create := services.CreateFromCompose
	if service.Template == nil {
		create = services.CreateFromForm
	}
	record, err := create(u, service)
	if err != nil {
		return "", err
	}
	if _, err := dns.New(u).Resource(record, p.Team, p.Access.Allows("write", "", "", "")).QueueAutomatic(nil); err != nil {
		return "", err
	}
	if service.Template == nil {
		created, err := models.Of[models.Service](record)
		if err != nil {
			return "", err
		}
		if err := services.ApplyPrerequisites(u, created); err != nil {
			return "", err
		}
	}
	return c.RouteURL("project.service.configuration", append(p.Params(), "service_uuid", record.UUID())...), nil
}

func (n *Pending) Props(c *webauth.Context, u *apiwrite.Unit, destination, image string, chosen bool) (inertia.Props, error) {
	var shownImage, logo, dark any
	if image != "" {
		shownImage = image
	}
	name := n.kind
	if n.template != nil {
		name = n.template.Key
		catalog, err := composestore.Catalog(u)
		if err != nil {
			return nil, err
		}
		for _, entry := range catalog {
			if entry.Key == name {
				urls := logos.TemplateProps(c, entry.Data.Get("logo"))
				logo, dark = urls.Get("logo"), urls.Get("logo_dark")
			}
		}
	}
	return inertia.P("type", n.kind, "destination", destination, "databaseImage", shownImage, "createOnLoad", chosen, "pendingName", apiwrite.Headline(name), "pendingLogo", logo, "pendingLogoDark", dark), nil
}

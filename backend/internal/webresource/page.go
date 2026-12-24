// Package webresource serves the configuration pages of applications, databases and services: the frame around every
// section (App\Http\Controllers\Web\Resource\ResourceLayout), and the registry of the sections.
package webresource

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/internal/webplace"
)

// Page is one request for an application, a database or a service: its webplace.Place with the transaction of the request.
type Page struct {
	*webauth.Context
	Unit                 *apiwrite.Unit
	Place                *webplace.Place
	Type                 string // application, database or service
	Record               *apiwrite.Record
	Project, Environment webplace.Parent
	TeamID               int64
	Access               *webauth.Access

	link       *apiwrite.Record
	linkLoaded bool
	settings   *apiwrite.Record
	host       *Host
}

// Of makes the page of a place.
func Of(c *webauth.Context, place *webplace.Place) *Page {
	return &Page{Context: c, Unit: place.Unit(), Place: place, Type: place.Type, Record: place.Resource, Project: place.Project,
		Environment: place.Environment, TeamID: place.Team, Access: place.Access}
}

// Open is ConfigurationResource::fromRequest(): the resource of a route under project/{project_uuid}.
func Open(c *webauth.Context, u *apiwrite.Unit) (*Page, error) {
	place, err := webplace.FromRoute(c, u)
	if err != nil {
		return nil, err
	}
	return Of(c, place), nil
}

// OpenUUID is ConfigurationResource::fromUuid(): the resource in any team of the user.
func OpenUUID(c *webauth.Context, u *apiwrite.Unit, kind, uuid string) (*Page, error) {
	place, err := webplace.FromUUID(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	c.ActIn(u, place.Team)
	return Of(c, place), nil
}

// Acting is the write service for the user in the team of the resource.
func (p *Page) Acting() *apiwrite.Service { return (&apiwrite.Call{Unit: p.Unit}).Acting() }

// noDatabase tells whether the lookup in all database models failed, and not that of the project or the environment.
func noDatabase(err error) bool {
	var abort *webauth.Abort
	return errors.As(err, &abort) && strings.Contains(abort.Message, `[Illuminate\Database\Eloquent\Model]`)
}

// Link is the path of a route of this resource without its prefix, for example "tags" for project.application.tags.
func (p *Page) Link(name string, more ...string) string {
	return p.routePath("project."+p.Type+"."+name, more...)
}

func (p *Page) routePath(route string, more ...string) string {
	return p.Path(route, p.Place.Parameters(more...)...)
}

// Can is Gate::allows($ability, $resource).
func (p *Page) Can(ability string) (bool, error) { return p.Place.Can(ability) }

// ManagedReason is ManagedResources::denyReason(), or "" for a resource that no file manages.
func (p *Page) ManagedReason() (string, error) { return p.Place.Managed() }

// CanIgnoringFile is ManagedResources::canUpdateIgnoringFile(): the read-only lock of coolify.json does not hide values.
func (p *Page) CanIgnoringFile() bool { return p.Place.Allows("write") }

// Authorize is $this->authorize($ability, $resource) with the message of the policy.
func (p *Page) Authorize(ability string) error { return p.Place.Authorize(ability) }

// configLink is ManagedResources::link(): the coolify.json link that manages the resource, or nil.
func (p *Page) configLink() (*apiwrite.Record, error) {
	if p.linkLoaded || p.Record.Raw("config_key") == nil {
		return p.link, nil
	}
	link, err := webplace.First(p.Unit, "environment_config_link", "id", "environment_id=$1", p.Environment.ID)
	if err != nil {
		return nil, err
	}
	if link != nil && link.Raw("suspended_at") == nil {
		p.link = link
	}
	p.linkLoaded = true
	return p.link, nil
}

// Settings are the settings of the application, or nil.
func (p *Page) Settings() (*apiwrite.Record, error) {
	if p.settings != nil {
		return p.settings, nil
	}
	settings, err := webplace.First(p.Unit, "application_setting", "id", "application_id=$1", p.Record.ID())
	p.settings = settings
	return settings, err
}

func (p *Page) setting(name string) (any, error) {
	settings, err := p.Settings()
	if err != nil || settings == nil {
		return nil, err
	}
	return settings.Raw(name), nil
}

// Unported stops the request without a change, so that PHP serves it.
type Unported string

func (e Unported) Error() string { return "unported: " + string(e) }

// write runs fn in the transaction of one request.
func write(c *webauth.Context, fn func(*apiwrite.Unit) (*webauth.Response, error)) (*webauth.Response, error) {
	var response *webauth.Response
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		response, err = fn(u)
		return err
	})
	if reason, ok := errors.AsType[Unported](err); ok {
		return webauth.Unported(string(reason)), nil
	}
	if err != nil {
		return nil, err
	}
	return response, nil
}

// Action is the handler of a mutation route of a section. It opens the resource and checks the ability, then runs fn in one
// transaction. An error rolls back, and a refusal is also an error toast; webauth.Keep keeps the rows. Pass "" when fn checks the ability itself.
func Action(ability string, fn func(*Page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := write(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := Open(c, u)
			if err != nil {
				return nil, err
			}
			if ability != "" {
				if err := p.Authorize(ability); err != nil {
					return nil, err
				}
			}
			return fn(p)
		})
		if text, ok := thrown(err); ok {
			return Error(c, E(text))
		}
		return response, err
	}
}

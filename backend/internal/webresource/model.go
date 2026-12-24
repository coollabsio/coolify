package webresource

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
)

// Status is $resource->status.
func (p *Page) Status() (string, error) { return p.status() }

// OpenModel is $class::findOrFail($id) and the view policy, for a resource class that Coolify stored itself.
func OpenModel(c *webauth.Context, u *apiwrite.Unit, class string, id int64) (*Page, error) {
	for _, kind := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if apiwrite.ModelOf(kind).Class != class {
			continue
		}
		record, err := webplace.First(u, kind, "id", "id=$1", id)
		if err != nil {
			return nil, err
		}
		if record == nil {
			break
		}
		name := "database"
		if kind == "application" || kind == "service" {
			name = kind
		}
		place, err := webplace.Of(c, u, name, record)
		if err != nil {
			return nil, err
		}
		if place == nil {
			return nil, webauth.Forbidden
		}
		return Of(c, place), nil
	}
	return nil, webauth.NotFound
}

// ResourceProp is the prop resource of a page with the frame.
func (p *Page) ResourceProp() (inertia.Props, error) { return p.resourceProp() }

// GitBased is $application->git_based().
func (p *Page) GitBased() bool { return p.gitBased() }

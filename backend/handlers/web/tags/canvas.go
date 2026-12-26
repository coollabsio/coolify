package tags

import (
	"app/internal/canvasview"
	"app/internal/inertia"
	"app/internal/places"
	"app/internal/webauth"
)

func Canvas(c *webauth.Context) (*webauth.Response, error) { return renderCanvas(c, nil) }

func renderCanvas(c *webauth.Context, errors inertia.Props) (*webauth.Response, error) {
	canvasview.Remember(c, "tags")
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Tags", canvasview.WithErrors(inertia.P("title", "Tags > Canvas | Coolify", "canvas", canvasview.Dataset(c, c.Team.ID, "mode", "tags", "endpoint", "/tags/canvas"),
		"listUrl", c.Path("tags.show"), "canvasUrl", c.Path("tags.canvas"), "storeTagUrl", canvasview.LinkIf(c, writes, "tags.canvas.store")), errors))
}

func StoreFromCanvas(c *webauth.Context) (*webauth.Response, error) {
	name, err := newTag(c)
	if err == nil {
		return c.Redirect(c.Path("tags.show", "tagName", name)), nil
	}
	return canvasview.Failed(c, err, true, c.Path("tags.canvas"), func(errors inertia.Props) (*webauth.Response, error) { return renderCanvas(c, errors) })
}

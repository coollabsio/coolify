// Package webvulnerabilities serves the findings, the packages and the actions of the Security page of a resource. It ports
// App\Http\Controllers\Web\ImageScan\ResourceVulnerabilitiesController.
package webvulnerabilities

import (
	"errors"
	"html"
	"net/http"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webplace"
)

// Register adds the routes. PHP answers updateImage of a standalone database, because Go does not restart one for a page yet.
func Register(app *webauth.App) {
	app.Handle("image-scan.vulnerabilities.show", get(show))
	app.Handle("image-scan.vulnerabilities.export", get(export))
	app.Handle("image-scan.vulnerabilities.packages", get(packages))
	app.Handle("image-scan.vulnerabilities.scan", post(scan))
	app.Handle("image-scan.vulnerabilities.ignore", post(ignore))
	app.Handle("image-scan.vulnerabilities.updateImage", post(updateImage))
	app.Handle("image-scan.vulnerabilities.updateImages", post(updateImages))
	app.Handle("image-scan.vulnerabilities.rebuild", post(rebuild))
	app.Handle("image-scan.vulnerabilities.removeOverride", post(removeOverride))
}

// page is ResourceFindings of a resource that the user can view.
type page struct {
	*apivulnerabilities.ResourcePage
	*webplace.Place
	c *webauth.Context
	u *apiwrite.Unit
}

// open is ResourceFindings::find(): the resource in any team of the user.
func open(c *webauth.Context, u *apiwrite.Unit) (*page, error) {
	place, err := webplace.FromUUID(c, u, c.Params["resource_type"], c.Params["resource_uuid"])
	var abort *webauth.Abort
	if errors.As(err, &abort) && abort.Status == http.StatusNotFound {
		return nil, webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	findings, err := apivulnerabilities.LoadResourcePage(u, place.Team, place.Type, place.Resource.UUID())
	if err != nil {
		return nil, err
	}
	if findings == nil {
		return nil, webauth.NotFound
	}
	return &page{findings, place, c, u}, nil
}

func get(handler func(*page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (response *webauth.Response, err error) {
		err = c.Write(func(u *apiwrite.Unit) error {
			p, err := open(c, u)
			if err == nil {
				response, err = handler(p)
			}
			return err
		})
		return response, err
	}
}

// toast is a message of an action. An empty one shows nothing.
type toast struct{ kind, title, text string }

func success(text string) toast { return toast{kind: "success", text: text} }
func failure(text string) toast { return toast{kind: "error", text: text} }

// refused rolls the changes back and shows a toast. restore changes back what is committed already.
type refused struct {
	toast
	cause   error
	restore func(*apiwrite.Unit) error
}

func (r *refused) Error() string { return r.text }
func (r *refused) Unwrap() error { return r.cause }

// inPHP is the reason why PHP must run an action. Nothing changed then.
type inPHP string

func (r inPHP) Error() string { return string(r) }

func escape(text string) string {
	return strings.NewReplacer("&#34;", "&quot;", "&#39;", "&#039;").Replace(html.EscapeString(strings.ToValidUTF8(text, "�")))
}

func post(action func(*page) (toast, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var t toast
		err := c.Write(func(u *apiwrite.Unit) error {
			p, err := open(c, u)
			if err == nil {
				t, err = action(p)
			}
			return err
		})
		var r *refused
		if errors.As(err, &r) {
			t, err = r.toast, nil
			if r.restore != nil {
				err = c.Write(r.restore)
			}
		}
		var reason inPHP
		if errors.As(err, &reason) {
			return webauth.Unported(string(reason)), nil
		}
		var invalid *invalidIgnore
		if errors.As(err, &invalid) {
			return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", invalid.errs.First(), "errors", invalid.errs))
		}
		if err != nil {
			return nil, err
		}
		toasts := []any{}
		if t.kind != "" {
			var title any
			if t.title != "" {
				title = escape(t.title)
			}
			toasts = append(toasts, []any{t.kind, title, escape(t.text)})
		}
		return c.JSON(http.StatusOK, inertia.P("toasts", toasts))
	}
}

func (p *page) cache() remote.RedisCache {
	return remote.RedisCache{Values: p.c.App.Redis, Prefix: p.c.App.CachePrefix}
}

func (p *page) class() string { return p.Resource.Model.Class }

// validated checks the input of an action. The error is the answer for the form.
func validated(in apiwrite.Input, fields ...apiwrite.FieldRules) error {
	if errs := in.Validate(nil, fields...); errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}

// updates tells whether the user can update a server.
func (p *page) updates(s *apivulnerabilities.PageServer) bool {
	team := p.c.User.TeamByID(s.Team)
	return team != nil && team.Admin()
}

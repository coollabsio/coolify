// Package webdeployments serves the deployment pages of an application, the parts of a service, and the sections that
// deploy, route and schedule a resource. It ports DeploymentController, ServiceStackResourceController,
// StaticArchiveVersionController and their sections.
package webdeployments

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

// resource is the application, service or database of a request, with the fields of its place and its record.
type resource struct {
	*webplace.Place
	*apiwrite.Record
	page *webresource.Page
}

func of(p *webresource.Page) *resource { return &resource{p.Place, p.Record, p} }

// byUUID finds the resource of a poll or an action of an open page in every team of the user.
func byUUID(c *webauth.Context, u *apiwrite.Unit, kind, uuid string) (*resource, error) {
	p, err := webresource.OpenUUID(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	return of(p), nil
}

// authorize checks each ability in turn.
func (r *resource) authorize(abilities ...string) error {
	for _, ability := range abilities {
		if err := r.Authorize(ability); err != nil {
			return err
		}
	}
	return nil
}

// settings are the application settings.
func (r *resource) settings(u *apiwrite.Unit) (*apiwrite.Record, error) {
	settings, err := webplace.First(u, "application_setting", "id", "application_id=$1", r.ID())
	if err == nil && settings == nil {
		err = errors.New("the application has no settings")
	}
	return settings, err
}

// server is destination.server, or nil.
func (r *resource) server(u *apiwrite.Unit) (*apiwrite.Record, error) {
	table := "standalone_dockers"
	if strings.HasSuffix(r.Text("destination_type"), "SwarmDocker") {
		table = "swarm_dockers"
	}
	return webplace.First(u, "server", "id", "id=(SELECT server_id FROM "+table+" WHERE id=$1)", r.Raw("destination_id"))
}

// timezone is getServerTimezone(). The empty name stands for UTC.
func timezone(u *apiwrite.Unit, server *apiwrite.Record) (string, error) {
	if server == nil {
		return "", nil
	}
	settings, err := u.ServerSettings(server.ID())
	if err != nil || settings == nil {
		return "", err
	}
	return settings.Text("server_timezone"), nil
}

type toast = webresource.Toast

func success(description string) toast {
	return toast{Type: "success", Title: "Success", Text: description}
}

func failure(description string) toast {
	return toast{Type: "error", Title: "Error", Text: description}
}

// answer is SectionResponse::toasts($toasts, $data).
func answer(c *webauth.Context, data inertia.Props, toasts ...toast) (*webauth.Response, error) {
	return webresource.Toasts(c, slices.Clone(data), toasts...)
}

// e is e() of Laravel.
func e(text string) string { return webresource.E(text) }

// shown is the text of an exception that PHP shows to the user. Other errors are internal and give a 500.
func shown(err error) (string, bool) {
	if abort, ok := errors.AsType[*webauth.Abort](err); ok {
		return abort.Message, true
	}
	if invalid, ok := errors.AsType[*webauth.Invalid](err); ok {
		message := invalid.Errors[0].Message
		if more := len(invalid.Errors) - 1; more == 1 {
			message += " (and 1 more error)"
		} else if more > 1 {
			message += " (and " + strconv.Itoa(more) + " more errors)"
		}
		return message, true
	}
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return failed.Message, true
	}
	if refused, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return refused.Message, true
	}
	if reply, ok := apiwrite.Failure(err); ok {
		if body, ok := reply.Body.(*apiwrite.Map); ok {
			if errs, ok := body.Get("errors").(*apiwrite.Errors); ok {
				return errs.First(), true
			}
			return apiwrite.String(body.Get("message")), true
		}
	}
	var invalid *apiwrite.ValidationError
	if errors.As(err, &invalid) {
		return invalid.Message, true
	}
	return "", false
}

// validate is $request->validate() with the default messages.
func validate(c *webauth.Context, fields ...apiwrite.FieldRules) (apiwrite.Input, error) {
	in := c.Form()
	if errs := in.Validate(nil, fields...); errs.Any() {
		return in, webauth.Errors(errs)
	}
	return in, nil
}

type handler func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error)

// inUnit runs a handler in one transaction for the user.
func inUnit(h handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var response *webauth.Response
		err := c.Write(func(u *apiwrite.Unit) (err error) {
			response, err = h(c, u)
			return err
		})
		if reason, ok := errors.AsType[webresource.Unported](err); ok {
			return webauth.Unported(string(reason)), nil
		}
		return response, err
	}
}

// inTransaction is DB::transaction(): a failure undoes only its own writes, and its audit events keep the order of PHP.
func inTransaction(p *webresource.Page, fn func() error) error {
	return p.Unit.Savepoint(func() error { return p.Unit.InTransaction(fn) })
}

// teamWide is the gate useTeamCredentials: the user has write access on the whole team of the resource.
func teamWide(p *webresource.Page) bool { return p.Access.Allows("write", "", "", "") }

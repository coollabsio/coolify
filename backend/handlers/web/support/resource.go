// Package support serves the deployment pages of an application, the parts of a service, and the sections that
// deploy, route and schedule a resource. It ports DeploymentController, ServiceStackResourceController,
// StaticArchiveVersionController and their sections.
package support

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/services"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

// Resource is the application, service or database of a request, with the fields of its place and its record.
type Resource struct {
	*webplace.Place
	*apiwrite.Record
	Page *webresource.Page
}

func Of(p *webresource.Page) *Resource { return &Resource{p.Place, p.Record, p} }

// ByUUID finds the resource of a poll or an action of an open page in every team of the user.
func ByUUID(c *webauth.Context, u *apiwrite.Unit, kind, uuid string) (*Resource, error) {
	p, err := webresource.OpenUUID(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	return Of(p), nil
}

// AuthorizeAll checks each ability in turn.
func (r *Resource) AuthorizeAll(abilities ...string) error {
	for _, ability := range abilities {
		if err := r.Authorize(ability); err != nil {
			return err
		}
	}
	return nil
}

// Settings are the application settings.
func (r *Resource) Settings(u *apiwrite.Unit) (*apiwrite.Record, error) {
	settings, err := webplace.First(u, "application_setting", "id", "application_id=$1", r.ID())
	if err == nil && settings == nil {
		err = errors.New("the application has no settings")
	}
	return settings, err
}

// Server is destination.server, or nil.
func (r *Resource) Server(u *apiwrite.Unit) (*apiwrite.Record, error) {
	table := "standalone_dockers"
	if strings.HasSuffix(r.Text("destination_type"), "SwarmDocker") {
		table = "swarm_dockers"
	}
	return webplace.First(u, "server", "id", "id=(SELECT server_id FROM "+table+" WHERE id=$1)", r.Raw("destination_id"))
}

// Timezone is getServerTimezone(). The empty name stands for UTC.
func Timezone(u *apiwrite.Unit, server *apiwrite.Record) (string, error) {
	if server == nil {
		return "", nil
	}
	settings, err := u.ServerSettings(server.ID())
	if err != nil || settings == nil {
		return "", err
	}
	return settings.Text("server_timezone"), nil
}

type Toast = webresource.Toast

func Success(description string) Toast {
	return Toast{Type: "success", Title: "Success", Text: description}
}

func Failure(description string) Toast {
	return Toast{Type: "error", Title: "Error", Text: description}
}

// Answer is SectionResponse::toasts($toasts, $data).
func Answer(c *webauth.Context, data inertia.Props, toasts ...Toast) (*webauth.Response, error) {
	return webresource.Toasts(c, slices.Clone(data), toasts...)
}

// E is e() of Laravel.
func E(text string) string { return webresource.E(text) }

// Shown is the text of an exception that PHP shows to the user. Other errors are internal and give a 500.
func Shown(err error) (string, bool) {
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

// Validate is $request->validate() with the default messages.
func Validate(c *webauth.Context, fields ...apiwrite.FieldRules) (apiwrite.Input, error) {
	in := c.Form()
	if errs := in.Validate(nil, fields...); errs.Any() {
		return in, webauth.Errors(errs)
	}
	return in, nil
}

type handler func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error)

// InUnit runs a handler in one transaction for the user.
func InUnit(h handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var response *webauth.Response
		err := c.Write(func(u *apiwrite.Unit) (err error) {
			response, err = h(c, u)
			return err
		})
		return response, err
	}
}

// InTransaction is DB::transaction(): a failure undoes only its own writes, and its audit events keep the order of PHP.
func InTransaction(p *webresource.Page, fn func() error) error {
	return p.Unit.Savepoint(func() error { return p.Unit.InTransaction(fn) })
}

// TeamWide is the gate useTeamCredentials: the user has write access on the whole team of the resource.
func TeamWide(p *webresource.Page) bool { return p.Access.Allows("write", "", "", "") }

// SaveSettings is saveApplicationSettingsWithAudit().
func SaveSettings(u *apiwrite.Unit, app *Resource, settings *apiwrite.Record) error {
	changed := []any{}
	for _, field := range settings.Dirty() {
		if !apiwrite.LooseEqual(settings.Original(field), settings.Get(field)) {
			changed = append(changed, field)
		}
	}
	if err := u.Save(settings); err != nil || len(changed) == 0 {
		return err
	}
	return u.Audit("ui.application.settings_updated", apiwrite.M("team_id", app.Team, "application_uuid", app.UUID(), "application_name", app.Get("name"), "changed_fields", changed))
}

func DeploymentURL(c *webauth.Context, app *Resource, uuid string) string {
	return c.Path("project.application.deployment.show", app.Parameters("deployment_uuid", uuid)...)
}

var OnlyApplication = []string{"application"}

// Refusal is the text of an exception that a page of a service shows in a toast. Other errors are internal.
func Refusal(err error) (string, bool) {
	if refused, ok := errors.AsType[*compose.Error](err); ok {
		return refused.Message, true
	}
	if message, ok := services.Rejected(err); ok {
		return message, true
	}
	// The queue refuses a preview that does not exist.
	if message := `No query results for model [App\Models\ApplicationPreview].`; err.Error() == message {
		return message, true
	}
	return Shown(err)
}

package main

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/pictures"
	"app/internal/serversetup"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.index.store", storeProject)
		app.Handle("project.environment.store", storeEnvironment)
		app.Handle("project.edit", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := findPlace(c, false)
			if err != nil {
				return nil, err
			}
			return editPage(c, p, nil)
		})
		app.Handle("project.edit.update", updateProject)
		app.Handle("project.destroy", destroyPlace)
		app.HandleUpload("project.icon.store", 32<<20, storeProjectIcon)
		app.Handle("project.icon.destroy", deleteProjectIcon)
		app.Handle("project.icon", showProjectIcon)
		app.Handle("project.environment.edit", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := findPlace(c, false)
			if err != nil {
				return nil, err
			}
			return environmentEditPage(c, p, nil)
		})
		app.Handle("project.environment.update", updateEnvironment)
		app.Handle("project.environment.destroy", destroyPlace)
	})
}

// newProject is App\Actions\Project\CreateProject. It returns the path of the new project.
func newProject(c *webauth.Context) (path string, err error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return "", err
	}
	if !access.Allows("write", "", "", "") {
		return "", webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
			apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
			return apiwrite.Invalid(errs)
		}
		description := in.Get("description")
		if description == nil {
			description = ""
		}
		created, err := u.Create("project", apiwrite.M("name", in.Get("name"), "description", description, "team_id", c.Team.ID))
		if err != nil {
			return err
		}
		production, err := u.Load("environment", "project_id=$1 AND name='production'", created.ID())
		if err == nil {
			path = c.Path("project.resource.index", "project_uuid", created.UUID(), "environment_uuid", production.UUID())
		}
		return err
	})
	return path, err
}

func storeProject(c *webauth.Context) (*webauth.Response, error) {
	path, err := newProject(c)
	if err == nil {
		return c.Redirect(path), nil
	}
	text, err := webshell.ErrorText(c, err)
	if err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	if c.RefererPath() == c.Path("dashboard") {
		c.RenderAs(c.Path("dashboard"))
		return dashboardPage(c)
	}
	c.RenderAs(c.Path("project.index"))
	return projectList(c)
}

// environmentRules validates the name and the description. ignore is the environment that keeps its name.
func environmentRules(u *apiwrite.Unit, in apiwrite.Input, project, ignore int64) error {
	messages := apiwrite.MessagesOf("combinedMessages()")
	errs := in.Validate(messages, apiwrite.F("name", apiwrite.RulesOf("nameRules()")...))
	if !errs.Any() {
		taken, err := u.Exists("environments WHERE name=$1 AND project_id=$2 AND id<>$3", in.Text("name"), project, ignore)
		if err != nil {
			return err
		}
		if taken {
			errs.Add("name", "Environment with this name already exists.")
		}
	}
	if errs.Merge(in.Validate(messages, apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...))).Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// newEnvironment is App\Actions\Project\CreateEnvironment with the policy `update` on the project.
func newEnvironment(c *webauth.Context, p *place) (uuid string, err error) {
	if !p.access.Allows("write", p.project.uuid, "", "") {
		return "", webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if err := environmentRules(u, in, p.project.id, 0); err != nil {
			return err
		}
		created, err := u.Create("environment", apiwrite.M("name", in.Get("name"), "project_id", p.project.id))
		if err == nil {
			uuid = created.UUID()
		}
		return err
	})
	return uuid, err
}

func storeEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	uuid, err := newEnvironment(c, p)
	if err == nil {
		return c.Redirect(c.Path("project.resource.index", "project_uuid", p.project.uuid, "environment_uuid", uuid)), nil
	}
	text, err := webshell.ErrorText(c, err)
	if err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	c.RenderAs(c.Path("project.show", "project_uuid", p.project.uuid))
	return environmentsPage(c, p)
}

// fields are the values of the settings form after a failed save.
func fields(c *webauth.Context) inertia.Props {
	return inertia.P("name", c.Input["name"], "description", c.Input["description"])
}

func editPage(c *webauth.Context, p *place, values inertia.Props) (*webauth.Response, error) {
	icon, err := c.ImageURL(p.project.icon, "project.icon", "project_uuid", p.project.uuid)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	return c.Render("Project/Edit", inertia.P(
		"title", webshell.Limit(p.project.name, 10)+" > Edit | Coolify",
		"project", inertia.P("uuid", p.project.uuid, "name", p.project.name, "description", p.project.description, "iconUrl", icon),
		"values", orNull(values),
		"urls", inertia.P("update", c.Path("project.edit.update", p.params()...), "icon", c.Path("project.icon.store", p.params()...),
			"destroy", c.Path("project.destroy", p.params()...)),
		"breadcrumbs", breadcrumbs))
}

func showProjectIcon(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	if !access.OpensProject(c.Params["project_uuid"]) {
		return nil, webauth.Missing("Project")
	}
	var contents []byte
	err = c.Write(func(u *apiwrite.Unit) error {
		project, err := u.Load("project", "team_id=$1 AND uuid=$2", c.Team.ID, c.Params["project_uuid"])
		if err == nil && project == nil {
			err = webauth.Missing("Project")
		}
		if err != nil {
			return err
		}
		contents, err = pictures.Contents(u, project, "icon")
		return err
	})
	if err == nil && contents == nil {
		err = webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	return &webauth.Response{Status: http.StatusOK, Body: contents, Header: http.Header{"Content-Type": {"image/jpeg"}, "Cache-Control": {"immutable, max-age=31536000, private"}}}, nil
}

func storeProjectIcon(c *webauth.Context) (*webauth.Response, error) {
	return changeProjectIcon(c, "Project icon updated.", func(p *place) (func(u *apiwrite.Unit, project *apiwrite.Record) error, error) {
		var icon *apiwrite.File
		if file, sent := c.Files["icon"]; sent {
			icon = &apiwrite.File{Path: file.Path, Size: file.Size, Name: file.Name}
		}
		contents, errs, err := pictures.Check("icon", icon)
		if err == nil && errs.Any() {
			err = webauth.Errors(errs)
		}
		return func(u *apiwrite.Unit, project *apiwrite.Record) error {
			return pictures.Store(u, project, "icon", "project-icons/"+p.project.uuid+"/icon.jpg", "project icon", contents)
		}, err
	})
}

func deleteProjectIcon(c *webauth.Context) (*webauth.Response, error) {
	return changeProjectIcon(c, "Project icon removed.", func(*place) (func(u *apiwrite.Unit, project *apiwrite.Record) error, error) {
		return func(u *apiwrite.Unit, project *apiwrite.Record) error {
			return pictures.Delete(u, project, "icon", true)
		}, nil
	})
}

func changeProjectIcon(c *webauth.Context, done string, prepare func(*place) (func(*apiwrite.Unit, *apiwrite.Record) error, error)) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.edit", p.params()...))
	err = webauth.Forbidden
	if p.allows("write") {
		var change func(*apiwrite.Unit, *apiwrite.Record) error
		if change, err = prepare(p); err == nil {
			err = c.Write(func(u *apiwrite.Unit) error {
				project, err := u.Load("project", "id=$1", p.project.id)
				if err != nil {
					return err
				}
				return change(u, project)
			})
		}
	}
	var refused pictures.Text
	if errors.As(err, &refused) {
		err = webshell.PlainText(refused)
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		webshell.FlashToast(c, webshell.Toast("error", text))
		return editPage(c, p, nil)
	}
	if p, err = findPlace(c, true); err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("success", done))
	return editPage(c, p, nil)
}

func orNull(props inertia.Props) any {
	if props == nil {
		return nil
	}
	return props
}

func updateProject(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.edit", p.params()...))
	if !p.allows("write") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			in := c.Form()
			if errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
				apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
				return apiwrite.Invalid(errs)
			}
			_, err := saveFields(u, "project", p.project.id, in)
			return err
		})
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		webshell.FlashToast(c, webshell.Toast("error", text))
		return editPage(c, p, fields(c))
	}
	if p, err = findPlace(c, true); err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("success", "Project updated."))
	return editPage(c, p, nil)
}

// saveFields returns the filled record, also when the database refuses it.
func saveFields(u *apiwrite.Unit, kind string, id int64, in apiwrite.Input) (*apiwrite.Record, error) {
	record, err := u.Load(kind, "id=$1", id)
	if err != nil {
		return nil, err
	}
	if err := record.Fill(apiwrite.M("name", in.Get("name"), "description", in.Get("description"))); err != nil {
		return nil, err
	}
	return record, u.Save(record)
}

// destroyPlace is the delete dialog of a project or an environment. A record with resources stays.
func destroyPlace(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	kind, id, name, busy, redirect := "project", p.project.id, p.project.name, "has resources defined, please delete them first.", c.Path("project.index")
	where := "environment_id IN (SELECT id FROM environments WHERE project_id=$1)"
	if p.environment != nil {
		kind, id, name, busy, redirect = "environment", p.environment.id, p.environment.name, "has defined resources, please delete them first.", c.Path("project.show", "project_uuid", p.project.uuid)
		where = "environment_id=$1"
	}
	used := ""
	if !p.allows("delete") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			for _, table := range resourceTables {
				found, err := u.Exists(table+" WHERE deleted_at IS NULL AND "+where, id)
				if err != nil {
					return err
				}
				if found {
					used = "<strong>" + map[string]string{"project": "Project ", "environment": "Environment "}[kind] + serversetup.EscapeHTML(name) + "</strong> " + busy
					return nil
				}
			}
			record, err := u.Load(kind, "id=$1", id)
			if err != nil {
				return err
			}
			return u.Delete(record)
		})
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		used = serversetup.EscapeHTML(text)
	}
	if used != "" {
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("error", used)))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", redirect))
}

func environmentEditPage(c *webauth.Context, p *place, values inertia.Props) (*webauth.Response, error) {
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	status, err := configStatus(c, p.environment.id)
	if err != nil {
		return nil, err
	}
	// createAnyResource without an environment asks for the current team.
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	var clone any
	if access.Allows("write", "", "", "") {
		clone = c.Path("project.clone-me", p.params()...)
	}
	e := p.environment
	return c.Render("Project/EnvironmentEdit", inertia.P(
		"title", webshell.Limit(e.name, 10)+" > Edit | Coolify",
		"project", inertia.P("uuid", p.project.uuid, "name", p.project.name),
		"environment", inertia.P("uuid", e.uuid, "name", e.name, "description", e.description),
		"values", orNull(values), "canUpdate", p.allows("write"), "canDelete", p.allows("delete"), "cloneUrl", clone,
		"urls", inertia.P("update", c.Path("project.environment.update", p.params()...), "destroy", c.Path("project.environment.destroy", p.params()...)),
		"breadcrumbs", breadcrumbs, "configStatus", status, "configUrl", c.Path("project.environment.configuration", p.params()...)))
}

func updateEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.environment.edit", p.params()...))
	if !p.allows("write") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			in := c.Form()
			if err := environmentRules(u, in, p.project.id, p.environment.id); err != nil {
				return err
			}
			changed := *p.environment
			filled, err := saveFields(u, "environment", p.environment.id, in)
			if filled != nil {
				// After a failed save, for example of a name that exists in lower case, PHP shows the filled record.
				changed.name, _ = filled.Raw("name").(string)
				changed.description = nil
				if description, ok := filled.Raw("description").(string); ok {
					changed.description = &description
				}
				p.environment = &changed
			}
			return err
		})
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		webshell.FlashToast(c, webshell.Toast("error", text))
		return environmentEditPage(c, p, fields(c))
	}
	if p, err = findPlace(c, true); err != nil {
		return nil, err
	}
	return environmentEditPage(c, p, nil)
}

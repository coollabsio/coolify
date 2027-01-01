package projects

import (
	"errors"
	"net/http"

	"app/handlers/web/dashboard"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/pictures"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

func Store(c *webauth.Context) (*webauth.Response, error) {
	path, err := places.CreateProject(c)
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
		return dashboard.Show(c)
	}
	c.RenderAs(c.Path("project.index"))
	return Index(c)
}

func StoreEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	uuid, err := places.CreateEnvironment(c, p)
	if err == nil {
		return c.Redirect(c.Path("project.resource.index", "project_uuid", p.Project.UUID, "environment_uuid", uuid)), nil
	}
	text, err := webshell.ErrorText(c, err)
	if err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	c.RenderAs(c.Path("project.show", "project_uuid", p.Project.UUID))
	return environmentsPage(c, p)
}

// fields are the values of the settings form after a failed save.
func fields(c *webauth.Context) inertia.Props {
	return inertia.P("name", c.Input["name"], "description", c.Input["description"])
}

func Edit(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	return editPage(c, p, nil)
}

func editPage(c *webauth.Context, p *places.Place, values inertia.Props) (*webauth.Response, error) {
	icon, err := c.ImageURL(p.Project.Icon, "project.icon", "project_uuid", p.Project.UUID)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	return c.Render("Project/Edit", inertia.P(
		"title", phpvalue.Shorten(p.Project.Name, 10)+" > Edit | Coolify",
		"project", inertia.P("uuid", p.Project.UUID, "name", p.Project.Name, "description", p.Project.Description, "iconUrl", icon),
		"values", orNull(values),
		"urls", inertia.P("update", c.Path("project.edit.update", p.Params()...), "icon", c.Path("project.icon.store", p.Params()...),
			"destroy", c.Path("project.destroy", p.Params()...)),
		"breadcrumbs", breadcrumbs))
}

func Icon(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	if !access.OpensProject(c.Params["project_uuid"]) {
		return nil, webauth.Missing("Project")
	}
	var contents []byte
	err = c.Write(func(u *apiwrite.Unit) error {
		project, err := models.LoadOwnedRecord[models.Project](u, c.Team.ID, "uuid=$2", c.Params["project_uuid"])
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

func StoreIcon(c *webauth.Context) (*webauth.Response, error) {
	return changeProjectIcon(c, "Project icon updated.", func(p *places.Place) (func(u *apiwrite.Unit, project *apiwrite.Record) error, error) {
		var icon *apiwrite.File
		if file, sent := c.Files["icon"]; sent {
			icon = &apiwrite.File{Path: file.Path, Size: file.Size, Name: file.Name}
		}
		contents, errs, err := pictures.Check("icon", icon)
		if err == nil && errs.Any() {
			err = webauth.Errors(errs)
		}
		return func(u *apiwrite.Unit, project *apiwrite.Record) error {
			return pictures.Store(u, project, "icon", "project-icons/"+p.Project.UUID+"/icon.jpg", "project icon", contents)
		}, err
	})
}

func DestroyIcon(c *webauth.Context) (*webauth.Response, error) {
	return changeProjectIcon(c, "Project icon removed.", func(*places.Place) (func(u *apiwrite.Unit, project *apiwrite.Record) error, error) {
		return func(u *apiwrite.Unit, project *apiwrite.Record) error {
			return pictures.Delete(u, project, "icon", true)
		}, nil
	})
}

func changeProjectIcon(c *webauth.Context, done string, prepare func(*places.Place) (func(*apiwrite.Unit, *apiwrite.Record) error, error)) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.edit", p.Params()...))
	err = webauth.Forbidden
	if p.Allows("write") {
		var change func(*apiwrite.Unit, *apiwrite.Record) error
		if change, err = prepare(p); err == nil {
			err = c.Write(func(u *apiwrite.Unit) error {
				project, err := u.Load("project", "id=$1", p.Project.ID)
				if err != nil {
					return err
				}
				return change(u, project)
			})
		}
	}
	var refused pictures.Text
	if errors.As(err, &refused) {
		err = webauth.Refusal(refused)
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		webshell.FlashToast(c, webshell.Toast("error", text))
		return editPage(c, p, nil)
	}
	if p, err = places.Find(c, true); err != nil {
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

func Update(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.edit", p.Params()...))
	if !p.Allows("write") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			in := c.Form()
			if errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
				apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
				return apiwrite.Invalid(errs)
			}
			_, err := saveFields(u, "project", p.Project.ID, in)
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
	if p, err = places.Find(c, true); err != nil {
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

// Destroy is the delete dialog of a project or an environment. A record with resources stays.
func Destroy(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	kind, id, name, busy, redirect := "project", p.Project.ID, p.Project.Name, "has resources defined, please delete them first.", c.Path("project.index")
	where := "environment_id IN (SELECT id FROM environments WHERE project_id=$1)"
	if p.Environment != nil {
		kind, id, name, busy, redirect = "environment", p.Environment.ID, p.Environment.Name, "has defined resources, please delete them first.", c.Path("project.show", "project_uuid", p.Project.UUID)
		where = "environment_id=$1"
	}
	used := ""
	if !p.Allows("delete") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			// The database keeps the records of clusters without their environment, so they count also when no list shows them.
			sources := []string{"node_workloads WHERE ", "node_stacks WHERE "}
			for _, table := range places.ResourceTables {
				sources = append(sources, table+" WHERE deleted_at IS NULL AND ")
			}
			for _, source := range sources {
				found, err := u.Exists(source+where, id)
				if err != nil {
					return err
				}
				if found {
					used = "<strong>" + map[string]string{"project": "Project ", "environment": "Environment "}[kind] + phpvalue.EscapeHTML(name) + "</strong> " + busy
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
		used = phpvalue.EscapeHTML(text)
	}
	if used != "" {
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("error", used)))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", redirect))
}

func EditEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	return environmentEditPage(c, p, nil)
}

func environmentEditPage(c *webauth.Context, p *places.Place, values inertia.Props) (*webauth.Response, error) {
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	status, err := configStatus(c, p)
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
		clone = c.Path("project.clone-me", p.Params()...)
	}
	var config any
	if p.Allows("read") {
		config = c.Path("project.environment.configuration", p.Params()...)
	}
	e := p.Environment
	return c.Render("Project/EnvironmentEdit", inertia.P(
		"title", phpvalue.Shorten(e.Name, 10)+" > Edit | Coolify",
		"project", inertia.P("uuid", p.Project.UUID, "name", p.Project.Name),
		"environment", inertia.P("uuid", e.UUID, "name", e.Name, "description", e.Description),
		"values", orNull(values), "canUpdate", p.Allows("write"), "canDelete", p.Allows("delete"), "cloneUrl", clone,
		"urls", inertia.P("update", c.Path("project.environment.update", p.Params()...), "destroy", c.Path("project.environment.destroy", p.Params()...)),
		"breadcrumbs", breadcrumbs, "configStatus", status, "configUrl", config))
}

func UpdateEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("project.environment.edit", p.Params()...))
	if !p.Allows("write") {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			in := c.Form()
			if err := places.ValidateEnvironment(u, in, p.Project.ID, p.Environment.ID); err != nil {
				return err
			}
			changed := *p.Environment
			filled, err := saveFields(u, "environment", p.Environment.ID, in)
			if filled != nil {
				// After a failed save, for example of a name that exists in lower case, PHP shows the filled record.
				changed.Name, _ = filled.Raw("name").(string)
				changed.Description = nil
				if description, ok := filled.Raw("description").(string); ok {
					changed.Description = &description
				}
				p.Environment = &changed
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
	if p, err = places.Find(c, true); err != nil {
		return nil, err
	}
	return environmentEditPage(c, p, nil)
}

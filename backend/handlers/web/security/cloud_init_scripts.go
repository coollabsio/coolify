package security

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

func scriptProps(c *webauth.Context, u *apiwrite.Unit, script *models.CloudInitScript) inertia.Props {
	uuid := phpvalue.OrEmpty(script.UUID)
	return inertia.P("uuid", uuid, "name", script.Name, "script", script.Script.Text(u.Crypt), "canUpdate", c.Team.Admin(), "canDelete", c.Team.Admin(),
		"urls", inertia.P("show", c.Path("security.cloud-init-scripts.show", "cloud_init_script_uuid", uuid),
			"update", c.Path("security.cloud-init-scripts.update", "script_uuid", uuid), "delete", c.Path("security.cloud-init-scripts.destroy", "script_uuid", uuid)))
}

func CloudInitScripts(c *webauth.Context) (*webauth.Response, error) { return scriptList(c, nil) }

func scriptList(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		// Scripts from before the uuid column get one.
		old, err := models.ListOwned[models.CloudInitScript](u.Ctx, c.Team.ID, "id", "uuid IS NULL")
		if err != nil {
			return err
		}
		for _, script := range old {
			id, err := apiwrite.NewPublicID()
			if err != nil {
				return err
			}
			if err := models.Update(u.Ctx, script, apiwrite.M("uuid", id)); err != nil {
				return err
			}
		}
		scripts, err := models.ListOwned[models.CloudInitScript](u.Ctx, c.Team.ID, "created_at DESC", "true")
		for _, script := range scripts {
			list = append(list, scriptProps(c, u, script).With("updatedAgo", ago(c, script.UpdatedAt, nil)))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudInitScripts", "Cloud-Init Scripts", inertia.P("scripts", list, "create", createProps(c, "security.cloud-init-scripts.store")), errs)
}

func withScript(c *webauth.Context, uuid string, fn func(u *apiwrite.Unit, script *models.CloudInitScript) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		script, err := find[models.CloudInitScript](c, u, uuid, "You do not have permission to view this cloud-init script.")
		if err != nil {
			return err
		}
		return fn(u, script)
	})
}

func CloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	return scriptPage(c, c.Params["cloud_init_script_uuid"], nil)
}

func scriptPage(c *webauth.Context, uuid string, errs *apiwrite.Errors) (*webauth.Response, error) {
	var props inertia.Props
	var name string
	err := withScript(c, uuid, func(u *apiwrite.Unit, script *models.CloudInitScript) error {
		name, props = script.Name, scriptProps(c, u, script)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudInitScript", name+" | Cloud-Init Scripts", inertia.P("script", props), errs)
}

func scriptForm(c *webauth.Context) (apiwrite.Input, *apiwrite.Errors, error) {
	form := c.Form()
	switch form.Get("script").(type) {
	case []any, *apiwrite.Map:
		// The YAML rule of PHP throws a TypeError.
		return apiwrite.Input{}, nil, &webauth.Abort{Status: 500, Message: "trim(): Argument #1 ($string) must be of type string, array given"}
	}
	in := apiwrite.Input{Map: apiwrite.M("name", form.Get("name"), "script", form.Get("script"))}
	errs := in.Validate(apiwrite.Messages{
		"name.required": "Script name is required.", "name.max": "Script name cannot exceed 255 characters.", "script.required": "Cloud-init script content is required.",
	}, apiwrite.F("name", "required|string|max:255"), apiwrite.F("script", "required", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)))
	return in, errs, nil
}

func auditScript(u *apiwrite.Unit, action string, script *models.CloudInitScript) error {
	return u.Audit("ui.cloud_init_script."+action, apiwrite.M("team_id", script.TeamID, "cloud_init_script_id", script.ID, "cloud_init_script_name", script.Name))
}

func StoreCloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	in, errs, err := scriptForm(c)
	c.RenderAs(c.Path("security.cloud-init-scripts"))
	if err != nil {
		return nil, err
	}
	if errs.Any() {
		return scriptList(c, errs)
	}
	err = func() error {
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		if err := sameTeam(c); err != nil {
			return err
		}
		return c.Write(func(u *apiwrite.Unit) error {
			script, err := models.Create[models.CloudInitScript](u.Ctx, apiwrite.M("team_id", c.Team.ID, "name", in.Get("name"), "script", in.Get("script")))
			if err != nil {
				return err
			}
			return auditScript(u, "created", script)
		})
	}()
	if err != nil {
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return scriptList(c, nil)
	}
	c.Flash("scriptSaved", true)
	webshell.FlashToast(c, webshell.Toast("success", "Cloud-init script created successfully."))
	return scriptList(c, nil)
}

func UpdateCloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	uuid := c.Params["script_uuid"]
	in, errs, broken := scriptForm(c)
	err := withScript(c, uuid, func(u *apiwrite.Unit, script *models.CloudInitScript) error {
		if broken != nil || errs.Any() {
			return nil
		}
		if err := models.Update(u.Ctx, script, in.Map); err != nil {
			return err
		}
		return auditScript(u, "updated", script)
	})
	if err != nil {
		return nil, err
	}
	inList := fromList(c)
	if inList {
		c.RenderAs(c.Path("security.cloud-init-scripts"))
	} else {
		c.RenderAs(c.Path("security.cloud-init-scripts.show", "cloud_init_script_uuid", uuid))
	}
	if broken != nil {
		return nil, broken
	}
	if !errs.Any() {
		c.Flash("scriptSaved", true)
		webshell.FlashToast(c, webshell.Toast("success", "Cloud-init script updated successfully."))
	}
	if inList {
		return scriptList(c, errs)
	}
	return scriptPage(c, uuid, errs)
}

func DeleteCloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	err := withScript(c, c.Params["script_uuid"], func(u *apiwrite.Unit, script *models.CloudInitScript) error {
		if err := models.Delete(u.Ctx, script); err != nil {
			return err
		}
		return auditScript(u, "deleted", script)
	})
	if err != nil {
		return nil, err
	}
	if fromList(c) {
		return c.JSON(200, []any{})
	}
	return c.JSON(200, inertia.P("redirect", c.Path("security.cloud-init-scripts")))
}

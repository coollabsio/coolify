package security

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webform"
)

func scriptProps(c *webauth.Context, script *apiwrite.Record) inertia.Props {
	return inertia.P("uuid", script.UUID(), "name", script.Get("name"), "script", script.Text("script"), "canUpdate", c.Team.Admin(), "canDelete", c.Team.Admin(),
		"urls", inertia.P("show", c.Path("security.cloud-init-scripts.show", "cloud_init_script_uuid", script.UUID()),
			"update", c.Path("security.cloud-init-scripts.update", "script_uuid", script.UUID()), "delete", c.Path("security.cloud-init-scripts.destroy", "script_uuid", script.UUID())))
}

func CloudInitScripts(c *webauth.Context) (*webauth.Response, error) { return scriptList(c, nil) }

func scriptList(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		// Scripts from before the uuid column get one.
		old, err := u.List("cloud_init_script", "id", "team_id=$1 AND uuid IS NULL", c.Team.ID)
		if err != nil {
			return err
		}
		for _, script := range old {
			id, err := apiwrite.NewPublicID()
			if err != nil {
				return err
			}
			if err := script.Set("uuid", id); err != nil {
				return err
			}
			if err := u.Save(script); err != nil {
				return err
			}
		}
		scripts, err := u.List("cloud_init_script", "created_at DESC", "team_id=$1", c.Team.ID)
		for _, script := range scripts {
			list = append(list, scriptProps(c, script).With("updatedAgo", ago(c, script, "updated_at", nil)))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudInitScripts", "Cloud-Init Scripts", inertia.P("scripts", list, "create", createProps(c, "security.cloud-init-scripts.store")), errs)
}

func withScript(c *webauth.Context, uuid string, fn func(u *apiwrite.Unit, script *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		script, err := find(c, u, "cloud_init_script", uuid, "You do not have permission to view this cloud-init script.")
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
	err := withScript(c, uuid, func(_ *apiwrite.Unit, script *apiwrite.Record) error {
		name, props = script.Text("name"), scriptProps(c, script)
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

func auditScript(u *apiwrite.Unit, action string, script *apiwrite.Record) error {
	return u.Audit("ui.cloud_init_script."+action, apiwrite.M("team_id", script.Raw("team_id"), "cloud_init_script_id", script.ID(), "cloud_init_script_name", script.Get("name")))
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
			script, err := u.Create("cloud_init_script", apiwrite.M("team_id", c.Team.ID, "name", in.Get("name"), "script", in.Get("script")))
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
	webform.Toast(c, "success", "Cloud-init script created successfully.")
	return scriptList(c, nil)
}

func UpdateCloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	uuid := c.Params["script_uuid"]
	in, errs, broken := scriptForm(c)
	err := withScript(c, uuid, func(u *apiwrite.Unit, script *apiwrite.Record) error {
		if broken != nil || errs.Any() {
			return nil
		}
		if err := script.Fill(in.Map); err != nil {
			return err
		}
		if err := u.Save(script); err != nil {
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
		webform.Toast(c, "success", "Cloud-init script updated successfully.")
	}
	if inList {
		return scriptList(c, errs)
	}
	return scriptPage(c, uuid, errs)
}

func DeleteCloudInitScript(c *webauth.Context) (*webauth.Response, error) {
	err := withScript(c, c.Params["script_uuid"], func(u *apiwrite.Unit, script *apiwrite.Record) error {
		if err := u.Delete(script); err != nil {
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

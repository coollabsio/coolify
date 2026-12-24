package websecurity

import (
	"fmt"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webcredentials"
	"app/internal/webform"
)

// cloudProviders is CheckCloudProviderToken::providerName().
var cloudProviders = map[string]string{"digitalocean": "DigitalOcean", "vultr": "Vultr", "hostinger": "Hostinger", "hetzner": "Hetzner"}

func cloudTokenProps(c *webauth.Context, token *apiwrite.Record) inertia.Props {
	provider, uuid := token.Text("provider"), token.UUID()
	url := func(action string) string { return c.Path("security.cloud-tokens."+action, "token_uuid", uuid) }
	return inertia.P("uuid", uuid, "name", token.Get("name"), "description", token.Get("description"), "provider", provider,
		"providerLabel", cloudProviders[provider], "providerName", cloudProviders[provider], "createdAt", format(token, "created_at", "2006-01-02 15:04"),
		"canUpdate", c.Team.Admin(), "canDelete", c.Team.Admin(), "urls", inertia.P("show", c.Path("security.cloud-tokens.show", "cloud_token_uuid", uuid),
			"update", url("update"), "validate", url("validate"), "delete", url("destroy")))
}

func showCloudTokens(c *webauth.Context) (*webauth.Response, error) { return cloudTokenList(c, nil) }

func cloudTokenList(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		// PHP reads the rows without an order.
		tokens, err := u.List("cloud_provider_token", "ctid", "team_id=$1", c.Team.ID)
		for _, token := range tokens {
			list = append(list, cloudTokenProps(c, token))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudTokens", "Cloud Tokens", inertia.P("tokens", list, "create", createProps(c, "security.cloud-tokens.store")), errs)
}

func withCloudToken(c *webauth.Context, uuid string, fn func(u *apiwrite.Unit, token *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		token, err := find(c, u, "cloud_provider_token", uuid, "You do not have permission to view this cloud token.")
		if err != nil {
			return err
		}
		return fn(u, token)
	})
}

func showCloudToken(c *webauth.Context) (*webauth.Response, error) {
	return cloudTokenPage(c, c.Params["cloud_token_uuid"], nil)
}

func cloudTokenPage(c *webauth.Context, uuid string, errs *apiwrite.Errors) (*webauth.Response, error) {
	var props inertia.Props
	var name string
	err := withCloudToken(c, uuid, func(_ *apiwrite.Unit, token *apiwrite.Record) error {
		name, props = token.Text("name"), cloudTokenProps(c, token)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudToken", name+" | Cloud Tokens", inertia.P("token", props), errs)
}

func storeCloudToken(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	c.RenderAs(c.Path("security.cloud-tokens"))
	in := c.Form().Only("provider", "token", "name", "description")
	if errs := webcredentials.CheckCloudToken(in); errs.Any() {
		return cloudTokenList(c, errs)
	}
	var token *apiwrite.Record
	err := sameTeam(c)
	if err == nil {
		token, err = webcredentials.CreateCloudToken(c, in, c.Team.ID)
	}
	if err == nil && token == nil {
		err = webform.Refusal("Invalid API token. Please check your token and try again.")
	}
	if err != nil {
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return cloudTokenList(c, nil)
	}
	c.Flash("tokenAdded", token.ID())
	webform.Toast(c, "success", "Cloud provider token added successfully.")
	return cloudTokenList(c, nil)
}

func auditCloudToken(u *apiwrite.Unit, action string, token *apiwrite.Record, more ...any) error {
	context := apiwrite.M("team_id", token.Raw("team_id"), "cloud_token_uuid", token.UUID(), "cloud_token_name", token.Get("name"), "provider", token.Get("provider"))
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return u.Audit("ui.cloud_token."+action, context)
}

func updateCloudToken(c *webauth.Context) (*webauth.Response, error) {
	uuid := c.Params["token_uuid"]
	in := c.Form().Only("name", "description")
	errs := in.Validate(apiwrite.Messages{"name.required": "Token name is required."}, apiwrite.F("name", "required|string|max:255"), apiwrite.F("description", "nullable|string|max:1000"))
	err := withCloudToken(c, uuid, func(u *apiwrite.Unit, token *apiwrite.Record) error {
		if errs.Any() {
			return nil
		}
		var description any
		if text := phpvalue.Trim(in.Text("description")); text != "" {
			description = text
		}
		if err := token.Fill(apiwrite.M("name", in.Get("name"), "description", description)); err != nil {
			return err
		}
		if err := u.Save(token); err != nil {
			return err
		}
		return auditCloudToken(u, "updated", token)
	})
	if err != nil {
		return nil, err
	}
	if !errs.Any() {
		webform.Toast(c, "success", "Cloud provider token updated.")
	}
	if fromList(c) {
		c.RenderAs(c.Path("security.cloud-tokens"))
		return cloudTokenList(c, errs)
	}
	c.RenderAs(c.Path("security.cloud-tokens.show", "cloud_token_uuid", uuid))
	return cloudTokenPage(c, uuid, errs)
}

func checkCloudToken(c *webauth.Context) (*webauth.Response, error) {
	var provider string
	valid := false
	err := withCloudToken(c, c.Params["token_uuid"], func(u *apiwrite.Unit, token *apiwrite.Record) error {
		provider = token.Text("provider")
		if err := u.Commit(); err != nil {
			return err
		}
		if cloudProviders[provider] != "" {
			request := webcredentials.TokenRequest(provider, token.Text("token"))
			switch provider {
			case "hetzner":
				request.URL += "?per_page=1"
			case "hostinger":
				request.Header = map[string]string{"Accept": "application/json"}
			}
			response, err := u.HTTP.Do(c, request)
			valid = err == nil && response.Successful()
		}
		return auditCloudToken(u, "validated", token, "valid", valid)
	})
	if err != nil {
		return nil, err
	}
	name := cloudProviders[provider]
	if name == "" {
		name = "Hetzner"
	}
	toast := webform.ToastJSON("error", name+" token validation failed. Please check the token.")
	if valid {
		toast = webform.ToastJSON("success", name+" token is valid.")
	}
	return c.JSON(200, inertia.P("toast", toast))
}

func destroyCloudToken(c *webauth.Context) (*webauth.Response, error) {
	var servers int64
	err := withCloudToken(c, c.Params["token_uuid"], func(u *apiwrite.Unit, token *apiwrite.Record) error {
		// Deleted servers count too: the delete of their cloud server can still wait in the queue.
		if err := u.Tx.QueryRowContext(c, "SELECT count(*) FROM servers WHERE cloud_provider_token_id=$1", token.ID()).Scan(&servers); err != nil || servers > 0 {
			return err
		}
		if err := auditCloudToken(u, "deleted", token); err != nil {
			return err
		}
		return u.Delete(token)
	})
	if err != nil {
		return nil, err
	}
	if servers > 0 {
		return c.JSON(200, inertia.P("deleted", false, "toast", webform.ToastJSON("error", fmt.Sprintf("Cannot delete this token. It is used by %d server(s), or a server delete that uses it is still running. Reassign those servers to a different token, or try again when the delete is done.", servers))))
	}
	if fromList(c) {
		return c.JSON(200, inertia.P("deleted", true))
	}
	return c.JSON(200, inertia.P("deleted", true, "redirect", c.Path("security.cloud-tokens")))
}

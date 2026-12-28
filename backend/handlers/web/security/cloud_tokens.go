package security

import (
	"fmt"

	"app/internal/apiwrite"
	"app/internal/cloudtokens"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// cloudProviders is CheckCloudProviderToken::providerName().
var cloudProviders = map[string]string{"digitalocean": "DigitalOcean", "vultr": "Vultr", "hostinger": "Hostinger", "hetzner": "Hetzner"}

func cloudTokenProps(c *webauth.Context, token *models.CloudProviderToken) inertia.Props {
	provider, uuid := token.Provider, token.UUID
	url := func(action string) string { return c.Path("security.cloud-tokens."+action, "token_uuid", uuid) }
	return inertia.P("uuid", uuid, "name", token.Name, "description", token.Description, "provider", provider,
		"providerLabel", cloudProviders[provider], "providerName", cloudProviders[provider], "createdAt", format(token.CreatedAt, "2006-01-02 15:04"),
		"canUpdate", c.Team.Admin(), "canDelete", c.Team.Admin(), "urls", inertia.P("show", c.Path("security.cloud-tokens.show", "cloud_token_uuid", uuid),
			"update", url("update"), "validate", url("validate"), "delete", url("destroy")))
}

func CloudTokens(c *webauth.Context) (*webauth.Response, error) { return cloudTokenList(c, nil) }

func cloudTokenList(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		// PHP reads the rows without an order.
		tokens, err := models.ListOwned[models.CloudProviderToken](u.Ctx, c.Team.ID, "ctid", "true")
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

func withCloudToken(c *webauth.Context, uuid string, fn func(u *apiwrite.Unit, token *models.CloudProviderToken) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		token, err := find[models.CloudProviderToken](c, u, uuid, "You do not have permission to view this cloud token.")
		if err != nil {
			return err
		}
		return fn(u, token)
	})
}

func CloudToken(c *webauth.Context) (*webauth.Response, error) {
	return cloudTokenPage(c, c.Params["cloud_token_uuid"], nil)
}

func cloudTokenPage(c *webauth.Context, uuid string, errs *apiwrite.Errors) (*webauth.Response, error) {
	var props inertia.Props
	var name string
	err := withCloudToken(c, uuid, func(_ *apiwrite.Unit, token *models.CloudProviderToken) error {
		name, props = phpvalue.OrEmpty(token.Name), cloudTokenProps(c, token)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return render(c, "Security/CloudToken", name+" | Cloud Tokens", inertia.P("token", props), errs)
}

func StoreCloudToken(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	c.RenderAs(c.Path("security.cloud-tokens"))
	in := c.Form().Only("provider", "token", "name", "description")
	if errs := cloudtokens.Check(in); errs.Any() {
		return cloudTokenList(c, errs)
	}
	var token *models.CloudProviderToken
	err := sameTeam(c)
	if err == nil {
		token, err = cloudtokens.Create(c, in, c.Team.ID)
	}
	if err == nil && token == nil {
		err = webauth.Refusal("Invalid API token. Please check your token and try again.")
	}
	if err != nil {
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return cloudTokenList(c, nil)
	}
	c.Flash("tokenAdded", token.ID)
	webshell.FlashToast(c, webshell.Toast("success", "Cloud provider token added successfully."))
	return cloudTokenList(c, nil)
}

func auditCloudToken(u *apiwrite.Unit, action string, token *models.CloudProviderToken, more ...any) error {
	context := apiwrite.M("team_id", token.TeamID, "cloud_token_uuid", token.UUID, "cloud_token_name", nil, "provider", token.Provider)
	if token.Name != nil {
		context.Set("cloud_token_name", *token.Name)
	}
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return u.Audit("ui.cloud_token."+action, context)
}

func UpdateCloudToken(c *webauth.Context) (*webauth.Response, error) {
	uuid := c.Params["token_uuid"]
	in := c.Form().Only("name", "description")
	errs := in.Validate(apiwrite.Messages{"name.required": "Token name is required."}, apiwrite.F("name", "required|string|max:255"), apiwrite.F("description", "nullable|string|max:1000"))
	err := withCloudToken(c, uuid, func(u *apiwrite.Unit, token *models.CloudProviderToken) error {
		if errs.Any() {
			return nil
		}
		var description any
		if text := phpvalue.Trim(in.Text("description")); text != "" {
			description = text
		}
		if err := models.Update(u.Ctx, token, apiwrite.M("name", in.Get("name"), "description", description)); err != nil {
			return err
		}
		return auditCloudToken(u, "updated", token)
	})
	if err != nil {
		return nil, err
	}
	if !errs.Any() {
		webshell.FlashToast(c, webshell.Toast("success", "Cloud provider token updated."))
	}
	if fromList(c) {
		c.RenderAs(c.Path("security.cloud-tokens"))
		return cloudTokenList(c, errs)
	}
	c.RenderAs(c.Path("security.cloud-tokens.show", "cloud_token_uuid", uuid))
	return cloudTokenPage(c, uuid, errs)
}

func ValidateCloudToken(c *webauth.Context) (*webauth.Response, error) {
	var provider string
	valid := false
	err := withCloudToken(c, c.Params["token_uuid"], func(u *apiwrite.Unit, token *models.CloudProviderToken) error {
		provider = token.Provider
		if err := u.Commit(); err != nil {
			return err
		}
		if cloudProviders[provider] != "" {
			request := cloudtokens.Request(provider, token.Token.Text(u.Crypt))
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
	toast := webshell.HtmlToast("error", name+" token validation failed. Please check the token.")
	if valid {
		toast = webshell.HtmlToast("success", name+" token is valid.")
	}
	return c.JSON(200, inertia.P("toast", toast))
}

func DeleteCloudToken(c *webauth.Context) (*webauth.Response, error) {
	var servers int
	err := withCloudToken(c, c.Params["token_uuid"], func(u *apiwrite.Unit, token *models.CloudProviderToken) (err error) {
		// Deleted servers count too: the delete of their cloud server can still wait in the queue.
		if servers, err = models.Count[models.Server](models.WithTrashed(u.Ctx), "cloud_provider_token_id=$1", token.ID); err != nil || servers > 0 {
			return err
		}
		if err := auditCloudToken(u, "deleted", token); err != nil {
			return err
		}
		return models.Delete(u.Ctx, token)
	})
	if err != nil {
		return nil, err
	}
	if servers > 0 {
		return c.JSON(200, inertia.P("deleted", false, "toast", webshell.HtmlToast("error", fmt.Sprintf("Cannot delete this token. It is used by %d server(s), or a server delete that uses it is still running. Reassign those servers to a different token, or try again when the delete is done.", servers))))
	}
	if fromList(c) {
		return c.JSON(200, inertia.P("deleted", true))
	}
	return c.JSON(200, inertia.P("deleted", true, "redirect", c.Path("security.cloud-tokens")))
}

// Package cloudtokens checks and creates cloud provider tokens for the pages. It ports App\Actions\CloudProviderToken. The
// caller checks the create policy.
package cloudtokens

import (
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

var tokenChecks = map[string]string{
	"hetzner":      "https://api.hetzner.cloud/v1/servers",
	"digitalocean": "https://api.digitalocean.com/v2/account",
	"vultr":        "https://api.vultr.com/v2/account",
	"hostinger":    "https://developers.hostinger.com/api/vps/v1/virtual-machines",
}

// Request asks a provider whether it accepts a token.
func Request(provider, token string) outbound.Request {
	url := tokenChecks[provider]
	if url == "" {
		url = tokenChecks["hetzner"]
	}
	return outbound.Request{Method: "GET", URL: url, Token: token, Timeout: 10 * time.Second}
}

// Check validates provider, token, name and description.
func Check(in apiwrite.Input) *apiwrite.Errors {
	return in.Validate(apiwrite.Messages{
		"provider.required": "Please select a cloud provider.", "provider.in": "Invalid cloud provider selected.",
		"token.required": "API token is required.", "name.required": "Token name is required.",
	}, apiwrite.F("provider", "required|string|in:hetzner,digitalocean,vultr,hostinger"), apiwrite.F("token", "required|string"),
		apiwrite.F("name", "required|string|max:255"), apiwrite.F("description", "nullable|string|max:1000"))
}

// Create is CreateCloudProviderToken::handle() after CheckCloudToken. It gives nil when the provider refuses the token.
func Create(c *webauth.Context, in apiwrite.Input, team int64) (token *models.CloudProviderToken, err error) {
	provider := in.Text("provider")
	request := Request(provider, in.Text("token"))
	if provider == "digitalocean" || provider == "hostinger" {
		request.Header = map[string]string{"Accept": "application/json"}
	}
	response, err := c.App.Write.HTTP.Do(c, request)
	if err != nil || !response.Successful() {
		return nil, c.Err()
	}
	var description any
	if text := phpvalue.Trim(in.Text("description")); text != "" {
		description = text
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		token, err = models.Create[models.CloudProviderToken](u.Ctx, apiwrite.M("team_id", team, "provider", provider, "token", in.Get("token"), "name", in.Get("name"), "description", description))
		if err != nil {
			return err
		}
		return u.Audit("ui.cloud_token.created", apiwrite.M("team_id", team, "cloud_token_uuid", token.UUID, "cloud_token_name", phpvalue.OrEmpty(token.Name), "provider", provider))
	})
	return token, err
}

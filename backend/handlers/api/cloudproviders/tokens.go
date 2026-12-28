// Package cloudproviders ports the cloud provider controllers of the API: tokens,
// cloud-init scripts, the lists of the providers and new servers. It also reads
// the Git sources.
package cloudproviders

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/models"
)

const tokenMissing = "Cloud provider token"

// validateURL has the request that proves a token.
var validateURL = map[string]string{
	"hetzner":      "https://api.hetzner.cloud/v1/servers",
	"digitalocean": "https://api.digitalocean.com/v2/account",
	"vultr":        "https://api.vultr.com/v2/account",
	"hostinger":    "https://developers.hostinger.com/api/vps/v1/virtual-machines",
}

// checkToken returns why the provider does not accept a token, or "".
func checkToken(c *apiwrite.Call, provider, token string) string {
	url := validateURL[provider]
	if url == "" {
		return "Unsupported provider."
	}
	header := map[string]string{}
	if provider == "hostinger" {
		header["Accept"] = "application/json"
	}
	response, err := c.HTTP.Do(c.Ctx, outbound.Request{Method: "GET", URL: url, Token: token, Header: header, Timeout: 10 * time.Second})
	if err != nil {
		return "Failed to validate token with provider API."
	}
	if !response.Successful() {
		return "Invalid " + provider + " token. Please check your API token."
	}
	return ""
}

func findToken(c *apiwrite.Call) (*models.CloudProviderToken, error) {
	token, err := models.Load[models.CloudProviderToken](c.Ctx, "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err == nil && token == nil {
		err = apiwrite.NotFound(tokenMissing)
	}
	if err != nil {
		return nil, err
	}
	return token, c.AuthorizeAdmin("")
}

func tokenContext(c *apiwrite.Call, token *models.CloudProviderToken, more ...any) *apiwrite.Map {
	var name any
	if token.Name != nil {
		name = *token.Name
	}
	context := apiwrite.M("team_id", c.P.TeamID, "cloud_token_uuid", token.UUID, "cloud_token_name", name, "provider", token.Provider)
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return context
}

func CreateToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("provider", "required|string|in:hetzner,digitalocean,vultr,hostinger"),
		apiwrite.F("token", "required|string"),
		apiwrite.F("name", "required|string|max:255"),
	).Extra(in, "provider", "token", "name")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if problem := checkToken(c, in.Text("provider"), in.Text("token")); problem != "" {
		return nil, apiwrite.FailMessage(400, problem)
	}
	token, err := models.Create[models.CloudProviderToken](c.Ctx, apiwrite.M("team_id", c.P.TeamID, "provider", in.Get("provider"), "token", in.Get("token"), "name", in.Get("name")))
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_token.created", tokenContext(c, token)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", token.UUID))
}

func UpdateToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("name", "required|string|max:255")).Extra(in, "name"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	if err := models.Update(c.Ctx, token, apiwrite.M("name", in.Get("name"))); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_token.updated", tokenContext(c, token, "changed_fields", []string{"name"})); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", token.UUID))
}

func DeleteToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	// A deleted server still needs its token until its delete at the provider is done.
	used, err := models.Exists[models.Server](models.WithTrashed(c.Ctx), "cloud_provider_token_id=$1", token.ID)
	if err != nil {
		return nil, err
	}
	if used {
		return nil, apiwrite.FailMessage(400, "Cannot delete token that is used by servers, or by a server delete that is still running. Try again when the delete is done.")
	}
	if err := models.Delete(c.Ctx, token); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_token.deleted", tokenContext(c, token)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Cloud provider token deleted.")
}

func ValidateToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	secret, err := token.Token.Open(c.Crypt)
	if err != nil {
		return nil, errors.New("cannot decrypt the cloud provider token")
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	problem := checkToken(c, token.Provider, secret)
	if err := c.Audit("api.cloud_token.validated", tokenContext(c, token, "valid", problem == "")); err != nil {
		return nil, err
	}
	message := problem
	if message == "" {
		message = "Token is valid."
	}
	return apiwrite.JSON(200, apiwrite.M("valid", problem == "", "message", message))
}

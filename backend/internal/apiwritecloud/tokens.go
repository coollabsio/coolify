// Package apiwritecloud ports the cloud provider controllers of the API: tokens,
// cloud-init scripts, the lists of the providers and new servers.
package apiwritecloud

import (
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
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

func findToken(c *apiwrite.Call) (*apiwrite.Record, error) {
	token, err := c.Load("cloud_provider_token", "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err == nil && token == nil {
		err = apiwrite.NotFound(tokenMissing)
	}
	if err != nil {
		return nil, err
	}
	return token, c.AuthorizeAdmin("")
}

func tokenContext(c *apiwrite.Call, token *apiwrite.Record, more ...any) *apiwrite.Map {
	context := apiwrite.M("team_id", c.P.TeamID, "cloud_token_uuid", token.UUID(), "cloud_token_name", token.Get("name"), "provider", token.Get("provider"))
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
	token, err := c.Create("cloud_provider_token", apiwrite.M("team_id", c.P.TeamID, "provider", in.Get("provider"), "token", in.Get("token"), "name", in.Get("name")))
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_token.created", tokenContext(c, token)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", token.UUID()))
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
	if err := token.Set("name", in.Get("name")); err != nil {
		return nil, err
	}
	if err := c.Save(token); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_token.updated", tokenContext(c, token, "changed_fields", []string{"name"})); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", token.UUID()))
}

func DeleteToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	// A deleted server still needs its token until its delete at the provider is done.
	used, err := c.Exists("servers WHERE cloud_provider_token_id=$1", token.ID())
	if err != nil {
		return nil, err
	}
	if used {
		return nil, apiwrite.FailMessage(400, "Cannot delete token that is used by servers, or by a server delete that is still running. Try again when the delete is done.")
	}
	if err := c.Delete(token); err != nil {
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
	secret, ok := token.Get("token").(string)
	if !ok {
		return nil, errors.New("cannot decrypt the cloud provider token")
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	problem := checkToken(c, token.Text("provider"), secret)
	if err := c.Audit("api.cloud_token.validated", tokenContext(c, token, "valid", problem == "")); err != nil {
		return nil, err
	}
	message := problem
	if message == "" {
		message = "Token is valid."
	}
	return apiwrite.JSON(200, apiwrite.M("valid", problem == "", "message", message))
}

func scriptContext(c *apiwrite.Call, script *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "cloud_init_script_uuid", script.UUID(), "cloud_init_script_name", script.Get("name"))
}

// scriptReply shows the script only to a token that can read sensitive data.
func scriptReply(c *apiwrite.Call, status int, script *apiwrite.Record) (*apiwrite.Response, error) {
	body := apiwrite.M("uuid", script.UUID(), "name", script.Get("name"), "created_at", script.Get("created_at"), "updated_at", script.Get("updated_at"))
	if c.P.Sensitive {
		body.Set("script", script.Get("script"))
	}
	return apiwrite.JSON(status, body)
}

func findScript(c *apiwrite.Call) (*apiwrite.Record, error) {
	script, err := c.Load("cloud_init_script", "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err == nil && script == nil {
		err = apiwrite.NotFound("Cloud-init script")
	}
	if err != nil {
		return nil, err
	}
	return script, c.AuthorizeAdmin("")
}

func CreateScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "required|string|max:255"),
		apiwrite.F("script", "required", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)),
	).Extra(in, "name", "script")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	script, err := c.Create("cloud_init_script", apiwrite.M("team_id", c.P.TeamID, "name", in.Get("name"), "script", in.Get("script")))
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_init_script.created", scriptContext(c, script)); err != nil {
		return nil, err
	}
	return scriptReply(c, 201, script)
}

func UpdateScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	script, err := findScript(c)
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "string|max:255"),
		apiwrite.F("script", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)),
	).Extra(in, "name", "script")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	changes := in.Only("name", "script")
	if err := script.Fill(changes.Map); err != nil {
		return nil, err
	}
	if err := c.Save(script); err != nil {
		return nil, err
	}
	fields := slices.DeleteFunc([]string{"name", "script"}, func(field string) bool { return !changes.Has(field) })
	context := scriptContext(c, script)
	context.Set("changed_fields", fields)
	if err := c.Audit("api.cloud_init_script.updated", context); err != nil {
		return nil, err
	}
	if err := c.Refresh(script); err != nil {
		return nil, err
	}
	return scriptReply(c, 200, script)
}

func DeleteScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	script, err := findScript(c)
	if err != nil {
		return nil, err
	}
	if err := c.Delete(script); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_init_script.deleted", scriptContext(c, script)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Cloud-init script deleted.")
}

package servers

import (
	"app/internal/apiwrite"
	"app/internal/registrylogins"
	"app/internal/serverstate"
)

func ListRegistries(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	state, ok, err := functional(c, server)
	if err != nil {
		return nil, err
	}
	users, err := registrylogins.Users(c.Unit, &registrylogins.By{Principal: &c.P, URL: c.URL}, state)
	if err != nil {
		return nil, err
	}
	if ok {
		// The command runs without an open transaction.
		if err := c.Commit(); err != nil {
			return nil, err
		}
		c.SlowReply(registrylogins.Reply)
	}
	rows, problem := registrylogins.Load(c.Ctx, c.Remote, state, ok, users)
	list := []any{}
	for _, row := range rows {
		list = append(list, row.Map())
	}
	return apiwrite.JSON(200, apiwrite.M("registries", list, "error", problem))
}

// reachable finds the server. The docker command after it runs without an open transaction.
func reachable(c *apiwrite.Call) (*serverstate.Server, error) {
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	state, ok, err := functional(c, server)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apiwrite.FailMessage(400, "The server is not reachable. Validate the server first.")
	}
	c.SlowReply(registrylogins.Reply)
	return state, c.Detach()
}

func LoginRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	allowed := []string{"registry", "username", "password"}
	input := in.Only(allowed...)
	if text, ok := input.Get("registry").(string); ok {
		input.Set("registry", registrylogins.Normalize(text))
	}
	errs := input.Validate(apiwrite.APIMessages(apiwrite.Messages{"registry.regex": registrylogins.Hint, "username.regex": "The username must not contain spaces."}),
		apiwrite.F("registry", "required", "string", "max:255", "regex:/"+registrylogins.Pattern+"/"),
		apiwrite.F("username", "required", "string", "max:255", `regex:/^[^\s]+$/`),
		apiwrite.F("password", "required", "string", "max:20000"),
	).Extra(in, allowed...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	server, err := reachable(c)
	if err != nil {
		return nil, err
	}
	registry, password := input.Text("registry"), input.Text("password")
	failed := registrylogins.LogIn(c.Ctx, c.Remote, server, registry, input.Text("username"), password)
	if err := registrylogins.Audit(c.Unit, "api", server, "login", registry, failed); err != nil {
		return nil, err
	}
	if failed != nil {
		return apiwrite.Message(400, "Login failed: "+failed.Error())
	}
	return apiwrite.Message(200, "Logged in to "+registry+".")
}

func onRegistry(c *apiwrite.Call) (string, *serverstate.Server, error) {
	registry := registrylogins.Normalize(c.Param("registry"))
	if len(registry) > 255 || !registrylogins.Valid(registry) {
		return "", nil, apiwrite.InvalidField("registry", registrylogins.Hint)
	}
	server, err := reachable(c)
	return registry, server, err
}

func CheckRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	registry, server, err := onRegistry(c)
	if err != nil {
		return nil, err
	}
	if err := registrylogins.Check(c.Ctx, c.Remote, server, registry); err != nil {
		return apiwrite.Message(400, "Login check failed: "+err.Error())
	}
	return apiwrite.Message(200, "The login for "+registry+" works.")
}

func LogoutRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	registry, server, err := onRegistry(c)
	if err != nil {
		return nil, err
	}
	failed := registrylogins.LogOut(c.Ctx, c.Remote, server, registry)
	if err := registrylogins.Audit(c.Unit, "api", server, "logout", registry, failed); err != nil {
		return nil, err
	}
	if failed != nil {
		return apiwrite.Message(400, "Logout failed: "+failed.Error())
	}
	return apiwrite.Message(200, "Logged out from "+registry+".")
}

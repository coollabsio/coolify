package apiwriteops

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	readConfig    = `cat "$HOME/.docker/config.json" 2>/dev/null || true`
	dockerTimeout = time.Minute
	// The reply waits for a connection and one command.
	dockerReply = 3 * dockerTimeout
)

var anyLineEnd = regexp.MustCompile(`\r\n|[\n\v\f\r]`)

func ListRegistries(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	state, ok, err := functional(c, server)
	if err != nil {
		return nil, err
	}
	users, err := registryUsers(c, server.ID())
	if err != nil {
		return nil, err
	}
	if state.IsBuild() {
		builds, err := buildUsers(c, server)
		if err != nil {
			return nil, err
		}
		users = append(users, builds...)
	}
	logins := map[string]registryLogin{}
	var problem any = "The server is not reachable. Validate the server to read its registry logins."
	if ok {
		// The command runs without an open transaction.
		if err := c.Commit(); err != nil {
			return nil, err
		}
		c.SlowReply(dockerReply)
		output, err := c.Remote.Run(c.Ctx, state.Server, []string{readConfig}, remote.Opts{})
		if problem = nil; err != nil {
			problem = "Could not read the Docker configuration on this server."
		} else {
			logins = savedLogins(output.Text)
		}
	}
	usedBy := map[string][]any{}
	for name := range logins {
		usedBy[name] = []any{}
	}
	for _, user := range users {
		usedBy[user.registry] = append(usedBy[user.registry], user.row)
	}
	list := []any{}
	for _, name := range slices.Sorted(maps.Keys(usedBy)) {
		login, loggedIn := logins[name]
		list = append(list, apiwrite.M("registry", name, "logged_in", loggedIn, "source", login.source, "username", login.username, "used_by", usedBy[name]))
	}
	return apiwrite.JSON(200, apiwrite.M("registries", list, "error", problem))
}

func registryArgument(registry string) string {
	if registry == dockerHub {
		return "" // Docker keeps Docker Hub logins under its own default key.
	}
	return " " + remote.Quote(registry)
}

// runDocker is DockerRegistryLogins::run(). The secrets do not appear in its error.
func runDocker(c *apiwrite.Call, server *serverstate.Server, command, emptyMessage string, secrets ...string) error {
	c.SlowReply(dockerReply)
	result, err := c.Remote.RunOnce(c.Ctx, server.Server, []string{command}, dockerTimeout, false)
	if err != nil {
		return err
	}
	if result.Code == 0 {
		return nil
	}
	var lines, dockerErrors []string
	for _, line := range anyLineEnd.Split(strings.Trim(result.Stderr+"\n"+result.Stdout, phpTrim), -1) {
		line = strings.Trim(strings.ReplaceAll(line, "Login did not succeed, error:", ""), phpTrim)
		if noise(line) {
			continue
		}
		lines = append(lines, line)
		if strings.HasPrefix(line, "Error") {
			dockerErrors = append(dockerErrors, line)
		}
	}
	if dockerErrors != nil {
		lines = dockerErrors
	}
	text := strings.Join(lines, " ")
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	if text == "" {
		text = emptyMessage
	}
	if text == "" {
		text = fmt.Sprintf("The command failed with exit code %d.", result.Code)
	}
	return errors.New(text)
}

func noise(line string) bool {
	return line == "" || slices.ContainsFunc([]string{"WARNING!", "Info ->", "Authenticating with existing credentials", "Control socket connect", "ControlSocket ", "Warning: Permanently added"},
		func(prefix string) bool { return strings.HasPrefix(line, prefix) }) ||
		strings.Contains(line, "credential-stores") || strings.Contains(line, "cannot perform an interactive login")
}

func auditRegistry(c *apiwrite.Call, server *apiwrite.Resource, action, registry string, failed error) error {
	outcome, level := "success", "info"
	if failed != nil {
		outcome, level = "failed", "warning"
	}
	return c.Audit("api.server.registry_"+action, apiwrite.M("server_uuid", server.UUID(), "server_name", server.Get("name"), "team_id", server.Get("team_id"),
		"registry", registry, "outcome", outcome), level)
}

// reachable finds the server. The docker command after it runs without an open transaction.
func reachable(c *apiwrite.Call) (*apiwrite.Resource, *serverstate.Server, error) {
	server, err := find(c)
	if err != nil {
		return nil, nil, err
	}
	state, ok, err := functional(c, server)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, apiwrite.FailMessage(400, "The server is not reachable. Validate the server first.")
	}
	return server, state, c.Detach()
}

func LoginRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	allowed := []string{"registry", "username", "password"}
	input := in.Only(allowed...)
	if text, ok := input.Get("registry").(string); ok {
		input.Set("registry", normalizeRegistry(text))
	}
	errs := input.Validate(apiwrite.APIMessages(apiwrite.Messages{"registry.regex": registryHint, "username.regex": "The username must not contain spaces."}),
		apiwrite.F("registry", "required", "string", "max:255", "regex:/"+registryPattern+"/"),
		apiwrite.F("username", "required", "string", "max:255", `regex:/^[^\s]+$/`),
		apiwrite.F("password", "required", "string", "max:20000"),
	).Extra(in, allowed...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	server, state, err := reachable(c)
	if err != nil {
		return nil, err
	}
	registry, password := input.Text("registry"), input.Text("password")
	secret := base64.StdEncoding.EncodeToString([]byte(password))
	failed := runDocker(c, state, "echo '"+secret+`' | base64 -d | docker --config "$HOME/.docker" login --username `+remote.Quote(input.Text("username"))+
		" --password-stdin"+registryArgument(registry), "", password, secret)
	if err := auditRegistry(c, server, "login", registry, failed); err != nil {
		return nil, err
	}
	if failed != nil {
		return apiwrite.Message(400, "Login failed: "+failed.Error())
	}
	return apiwrite.Message(200, "Logged in to "+registry+".")
}

func onRegistry(c *apiwrite.Call) (string, *apiwrite.Resource, *serverstate.Server, error) {
	registry := normalizeRegistry(c.Param("registry"))
	if len(registry) > 255 || !validRegistry.MatchString(registry) {
		return "", nil, nil, apiwrite.InvalidField("registry", registryHint)
	}
	server, state, err := reachable(c)
	return registry, server, state, err
}

func CheckRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	registry, _, state, err := onRegistry(c)
	if err != nil {
		return nil, err
	}
	command := `docker --config "$HOME/.docker" login` + registryArgument(registry) + " </dev/null"
	if err := runDocker(c, state, command, "There is no saved login for "+registry+" on this server."); err != nil {
		return apiwrite.Message(400, "Login check failed: "+err.Error())
	}
	return apiwrite.Message(200, "The login for "+registry+" works.")
}

func LogoutRegistry(c *apiwrite.Call) (*apiwrite.Response, error) {
	registry, server, state, err := onRegistry(c)
	if err != nil {
		return nil, err
	}
	failed := runDocker(c, state, `docker --config "$HOME/.docker" logout`+registryArgument(registry), "")
	if err := auditRegistry(c, server, "logout", registry, failed); err != nil {
		return nil, err
	}
	if failed != nil {
		return apiwrite.Message(400, "Logout failed: "+failed.Error())
	}
	return apiwrite.Message(200, "Logged out from "+registry+".")
}

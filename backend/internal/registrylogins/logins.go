package registrylogins

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	readConfig = `cat "$HOME/.docker/config.json" 2>/dev/null || true`
	timeout    = time.Minute
	// Reply is how long an answer can wait for a connection and one command.
	Reply = 3 * timeout
)

var anyLineEnd = regexp.MustCompile(`\r\n|[\n\v\f\r]`)

// By is the user who reads the list: the grants limit the resources in it, and URL makes a link from a path.
type By struct {
	Principal *access.Principal
	URL       func(path string) string
}

// Row is a registry that the server is logged in to or that a resource on it uses.
type Row struct {
	Registry         string
	LoggedIn         bool
	Source, Username any
	UsedBy           []any
}

// Map gives the fields in the order of PHP.
func (r Row) Map() *apiwrite.Map {
	return apiwrite.M("registry", r.Registry, "logged_in", r.LoggedIn, "source", r.Source, "username", r.Username, "used_by", r.UsedBy)
}

// Users is DockerRegistryLogins::usersOf().
func Users(u *apiwrite.Unit, by *By, server *apiwrite.Record, builds bool) ([]User, error) {
	list, err := users(u, by, server.ID())
	if err != nil || !builds {
		return list, err
	}
	more, err := buildUsers(u, by, server)
	return append(list, more...), err
}

// Load is ManageDockerRegistryLogin::load(). problem is nil or the text of the error. No transaction may be open.
func Load(ctx context.Context, runner *remote.Runner, server *serverstate.Server, functional bool, users []User) (rows []Row, problem any) {
	logins := map[string]Login{}
	if problem = "The server is not reachable. Validate the server to read its registry logins."; functional {
		var err error
		if logins, err = Saved(ctx, runner, server); err != nil {
			problem = "Could not read the Docker configuration on this server."
		} else {
			problem = nil
		}
	}
	usedBy := map[string][]any{}
	for name := range logins {
		usedBy[name] = []any{}
	}
	for _, user := range users {
		usedBy[user.registry] = append(usedBy[user.registry], user.row)
	}
	rows = []Row{}
	for _, name := range slices.Sorted(maps.Keys(usedBy)) {
		login, loggedIn := logins[name]
		rows = append(rows, Row{name, loggedIn, login.Source, login.Username, usedBy[name]})
	}
	return rows, problem
}

// Saved is DockerRegistryLogins::forServer(): the logins in the Docker configuration of the server.
func Saved(ctx context.Context, runner *remote.Runner, server *serverstate.Server) (map[string]Login, error) {
	output, err := runner.Run(ctx, server.Server, []string{readConfig}, remote.Opts{})
	if err != nil {
		return map[string]Login{}, err
	}
	return saved(output.Text), nil
}

// LogIn is DockerRegistryLogins::login().
func LogIn(ctx context.Context, runner *remote.Runner, server *serverstate.Server, registry, username, password string) error {
	secret := base64.StdEncoding.EncodeToString([]byte(password))
	return run(ctx, runner, server, "echo '"+secret+`' | base64 -d | docker --config "$HOME/.docker" login --username `+remote.Quote(username)+
		" --password-stdin"+argument(registry), "", password, secret)
}

// Check is DockerRegistryLogins::checkLogin(): it logs in with the saved credentials.
func Check(ctx context.Context, runner *remote.Runner, server *serverstate.Server, registry string) error {
	return run(ctx, runner, server, `docker --config "$HOME/.docker" login`+argument(registry)+" </dev/null", "There is no saved login for "+registry+" on this server.")
}

// LogOut is DockerRegistryLogins::logout().
func LogOut(ctx context.Context, runner *remote.Runner, server *serverstate.Server, registry string) error {
	return run(ctx, runner, server, `docker --config "$HOME/.docker" logout`+argument(registry), "")
}

// Audit is DockerRegistryLogins::audit(). source is "api" or "ui".
func Audit(u *apiwrite.Unit, source string, server *apiwrite.Record, action, registry string, failed error) error {
	outcome, level := "success", "info"
	if failed != nil {
		outcome, level = "failed", "warning"
	}
	return u.Audit(source+".server.registry_"+action, apiwrite.M("server_uuid", server.UUID(), "server_name", server.Get("name"), "team_id", server.Get("team_id"),
		"registry", registry, "outcome", outcome), level)
}

func argument(registry string) string {
	if registry == DockerHub {
		return "" // Docker keeps Docker Hub logins under its own default key.
	}
	return " " + remote.Quote(registry)
}

// run is DockerRegistryLogins::run(). The secrets do not appear in its error.
func run(ctx context.Context, runner *remote.Runner, server *serverstate.Server, command, emptyMessage string, secrets ...string) error {
	result, err := runner.RunOnce(ctx, server.Server, []string{command}, timeout, false)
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

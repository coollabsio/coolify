package terminal

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resources"
	webservers "app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

// notAllowed is the text for denied and unknown targets, so that resources of other teams stay hidden.
const notAllowed = "You are not allowed to open a terminal for this resource."

var containerName = apiwrite.PatternOf("CONTAINER_NAME_PATTERN")

// result is the answer of IssueTerminalSession. A nil field is unknown.
type result struct {
	token, failure                 any
	target                         bool // the access checks passed, so that a change of the mode can connect again
	mode, hasShell, attachPossible any
}

func (r result) answer(c *webauth.Context) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("token", r.token, "error", r.failure, "target", r.target, "mode", r.mode, "hasShell", r.hasShell, "attachAvailable", r.attachPossible))
}

func (r result) refuse(c *webauth.Context, message string) (*webauth.Response, error) {
	// PHP forgets here that the checks passed: the closure $fail has a copy of the first result.
	r.failure, r.target = message, false
	return r.answer(c)
}

func refused(c *webauth.Context, message string) (*webauth.Response, error) {
	return result{}.refuse(c, message)
}

// failure is IssueTerminalSession::sessionFailureMessage().
func failure(c *webauth.Context, err error) (*webauth.Response, error) {
	var (
		abort *webauth.Abort
		noKey *remote.NoKey
	)
	if errors.As(err, &noKey) || errors.As(err, &abort) && (abort.Status == http.StatusForbidden || abort.Status == http.StatusNotFound) {
		return refused(c, notAllowed)
	}
	message, ok := webaction.Message(err)
	if !ok {
		return nil, err
	}
	if message == "" {
		message = "Could not start the terminal session."
	}
	return refused(c, message)
}

// issue is IssueTerminalSession::run(): the token of a session on a server of the session team, or of a container on it.
func issue(c *webauth.Context, uuid, container string, isContainer bool, requested string) (*webauth.Response, error) {
	s, err := webservers.Find(c, uuid)
	if errors.As(err, new(*webauth.Abort)) || err == nil && !c.Team.Admin() {
		return refused(c, notAllowed)
	}
	if err != nil {
		return nil, err
	}
	if !s.Is("is_terminal_enabled") || s.Is("force_disabled") || s.IsTransferredAway() {
		return refused(c, "Terminal access is disabled on this server.")
	}
	r := result{target: true}
	if !isContainer {
		r.mode, r.attachPossible = "shell", false
		return r.issue(c, s, "")
	}
	if !containerName.Match(container) {
		return r.refuse(c, "The container name is not valid.")
	}
	status, err := proxy.ContainerStatus(c, c.App.Write.Remote, s.Server, container)
	if err != nil {
		return nil, err
	}
	if status != "running" {
		return r.refuse(c, "The container is not running.")
	}
	name, docker := remote.Quote(container), sudo(s)+"docker "
	run := func(command string, ignore bool) (string, error) {
		out, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{command}, remote.Opts{NoSudo: true, IgnoreErrors: ignore})
		return out.Text, err
	}
	_, err = run(docker+"exec "+name+" bash -c 'exit 0' 2>/dev/null || "+docker+"exec "+name+" sh -c 'exit 0' 2>/dev/null", false)
	shell := err == nil
	open, err := run(docker+"inspect --format '{{.Config.OpenStdin}}' "+name+" 2>/dev/null", true)
	attach := err == nil && strings.HasPrefix(strings.TrimSpace(open), "true")
	kind := "shell"
	if attach && requested != "shell" {
		kind = "attach"
	}
	r.hasShell, r.attachPossible, r.mode = shell, attach, kind
	if kind == "shell" && !shell {
		return r.refuse(c, "No shell is available in this container.")
	}
	return r.issue(c, s, container)
}

func (r result) issue(c *webauth.Context, s *webservers.Server, container string) (*webauth.Response, error) {
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	if r.token, err = newToken(c, env.Cache, "server", s.UUID, container, r.mode.(string)); err != nil {
		return nil, err
	}
	return r.answer(c)
}

// NodeConnect is NodeTerminalPage::connect() for a shell on a server of a cluster: the token of a host session on
// the node. The user must be an admin of the team of the node and have access to the whole team, as canAccessTerminal
// and the view policy of Node require.
func NodeConnect(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	if c.Team == nil || !c.Team.Admin() || node.TeamID != c.Team.ID {
		return refused(c, notAllowed)
	}
	access, err := c.AccessTo(node.TeamID)
	if err != nil {
		return nil, err
	}
	team := c.User.TeamByID(node.TeamID)
	if !clusternode.View(access) || team == nil || !team.Admin() {
		return refused(c, notAllowed)
	}
	if !node.IsReachable || !node.IsUsable {
		return refused(c, "Server is not ready.")
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	r := result{target: true, mode: "shell", attachPossible: false}
	if r.token, err = newToken(c, env.Cache, "node", node.UUID, "", "shell"); err != nil {
		return nil, err
	}
	return r.answer(c)
}

// sudo is the prefix for the Docker socket when the SSH user is not root.
func sudo(s *webservers.Server) string {
	if s.IsNonRoot() {
		return "sudo "
	}
	return ""
}

// containerCommand is TerminalSessionService::containerCommand().
func containerCommand(s *webservers.Server, container, mode string) string {
	name, docker := remote.Quote(container), sudo(s)+"docker "
	if mode != "attach" {
		return docker + "exec -it " + name + " sh -c " + remote.Quote(shellCommand)
	}
	// The recent output comes first, so that the console is not empty. Ctrl-P, Ctrl-Q leaves the process running.
	return docker + "logs --tail 200 " + name + ` 2>&1; exec ` + docker + `attach --detach-keys="ctrl-p,ctrl-q" --sig-proxy=false ` + name
}

type choice struct {
	server    *webservers.Server
	container string
}

func (o choice) target() string { return o.server.UUID + ":" + o.container }

// resource is an application, database or service with the servers that run it.
type resource struct {
	kind, uuid string
	hosts      []*resources.Host
	names      []string // the running containers of a database or service, from the saved status
}

// openResource is terminalResource(): the user can see the resource and is an admin in its team.
func openResource(c *webauth.Context, kind, uuid string) (r resource, err error) {
	r.kind = kind
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err := resources.OpenUUID(c, u, kind, uuid)
		if err != nil {
			return err
		}
		if team := c.User.TeamByID(p.TeamID); team == nil || !team.Admin() {
			return denied(adminsOnly)
		}
		r.uuid = p.Record.UUID()
		if r.hosts, err = p.Servers(); err != nil {
			return err
		}
		switch kind {
		case "database":
			if strings.Contains(p.Record.Text("status"), "running") {
				r.names = []string{r.uuid}
			}
		case "service":
			r.names, err = runningParts(u, p.Record.ID(), r.uuid)
		}
		return err
	})
	return r, err
}

// choices is ListTerminalContainers::run().
func (r resource) choices(c *webauth.Context) ([]choice, error) {
	var servers []*webservers.Server
	for _, host := range r.hosts {
		if !host.Functional {
			continue
		}
		s, err := webservers.Load(c, c.App.DB, host.ID)
		if err != nil {
			return nil, err
		}
		servers = append(servers, s)
	}
	slices.SortStableFunc(servers, func(a, b *webservers.Server) int { return enabled(b) - enabled(a) })
	var out []choice
	for _, s := range servers {
		found := r.names
		if r.kind == "application" {
			var err error
			if found, err = applicationContainers(c, s, r.uuid); err != nil {
				return nil, err
			}
		}
		if enabled(s) == 0 {
			continue
		}
		for _, name := range found {
			out = append(out, choice{server: s, container: name})
		}
	}
	slices.SortStableFunc(out, func(a, b choice) int { return strings.Compare(a.container, b.container) })
	return out, nil
}

func enabled(s *webservers.Server) int {
	if s.Is("is_terminal_enabled") {
		return 1
	}
	return 0
}

func applicationContainers(c *webauth.Context, s *webservers.Server, uuid string) ([]string, error) {
	listed, err := stopping.Deps{Env: &serverstate.Env{Remote: c.App.Write.Remote}}.ApplicationContainers(c, &stopping.Server{Server: s.Server}, uuid, 0, true)
	if _, damaged := errors.AsType[*json.SyntaxError](err); damaged {
		return nil, nil // The page then shows no containers, as PHP.
	}
	var names []string
	for _, container := range listed {
		if container.State == "running" {
			names = append(names, container.Names)
		}
	}
	return names, err
}

func runningParts(u *apiwrite.Unit, service int64, uuid string) ([]string, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT name FROM (
 SELECT 1 part,id,name FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL AND status LIKE '%running%' UNION ALL
 SELECT 2,id,name FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL AND status LIKE '%running%') parts ORDER BY part,id`, service)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name+"-"+uuid)
	}
	return names, rows.Err()
}

// Containers is ContainerTerminalController::containers().
func Containers(c *webauth.Context) (*webauth.Response, error) {
	if isCluster(c.Params["type"]) {
		return listClusterContainers(c)
	}
	resource, err := openResource(c, c.Params["type"], c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	found, err := resource.choices(c)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, o := range found {
		rows = append(rows, inertia.P("value", o.target(), "label", o.container+" · "+o.server.Name, "name", o.container, "server", o.server.Name))
	}
	return c.JSON(http.StatusOK, inertia.P("containers", rows))
}

// ResourceConnect is ContainerTerminalController::connect(). Every failure is a message for the terminal.
func ResourceConnect(c *webauth.Context) (*webauth.Response, error) {
	if err := validate(c, apiwrite.F("target", "nullable", "string", "max:512"), modeRule); err != nil {
		return nil, err
	}
	connect := connectResource
	switch kind := c.Params["type"]; {
	case kind == "server":
		connect = connectServer
	case isCluster(kind):
		connect = connectCluster
	}
	response, err := connect(c)
	if err != nil {
		return failure(c, err)
	}
	return response, nil
}

func connectServer(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if s.Is("force_disabled") {
		return refused(c, "Server is disabled.")
	}
	return issue(c, s.UUID, "", false, "")
}

// wrongTarget is the text for a target that is not "{server uuid}:{container name}", or "".
func wrongTarget(target string) string {
	if target == "" {
		return "Please select a container."
	}
	name := target
	if _, after, found := strings.Cut(target, ":"); found {
		name = after
	}
	if !containerName.Match(name) {
		return "Invalid container name format"
	}
	return ""
}

// connectResource starts a session in a container that Containers lists. issue checks that its server is in the session team.
func connectResource(c *webauth.Context) (*webauth.Response, error) {
	resource, err := openResource(c, c.Params["type"], c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	target := text(c, "target")
	if problem := wrongTarget(target); problem != "" {
		return refused(c, problem)
	}
	found, err := resource.choices(c)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(found, func(o choice) bool { return o.target() == target })
	if i < 0 {
		return refused(c, "Container not found.")
	}
	server := found[i].server
	if c.User.TeamByID(server.TeamID) == nil {
		return nil, webauth.Forbidden
	}
	if server.Is("force_disabled") {
		return refused(c, "Server is disabled.")
	}
	return issue(c, server.UUID, found[i].container, true, text(c, "mode"))
}

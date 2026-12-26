package servers

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/privatekeys"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serversetup"
	"app/internal/sshkeys"
	"app/internal/webaction"
	"app/internal/webauth"
)

var onboardingSteps = []string{"welcome", "explanation", "select-server-type", "private-key", "create-private-key", "create-server", "validate-server", "create-project", "create-resource"}

// onboardingState is the progress in the address of the page. The user can write anything there, so each action checks the
// records again.
type onboardingState struct {
	step                string
	serverType, keyType string // "" is null
	key, server         *int64
	project             *int64
}

// wholeNumber is filter_var() with FILTER_VALIDATE_INT. It is nil for anything else.
func wholeNumber(value any) *int64 {
	switch value.(type) {
	case nil, []any, *apiwrite.Map:
		return nil
	}
	text := strings.TrimSpace(apiwrite.String(value))
	n, err := strconv.ParseInt(text, 10, 64)
	digits := strings.TrimLeft(text, "+-")
	if err != nil || len(digits) > 1 && digits[0] == '0' {
		return nil
	}
	return &n
}

func newOnboardingState(get func(string) any) onboardingState {
	text := func(name string) string {
		value, _ := get(name).(string)
		return value
	}
	s := onboardingState{step: text("step"), serverType: text("selectedServerType"), keyType: text("privateKeyType"), key: wholeNumber(get("selectedExistingPrivateKey")),
		server: wholeNumber(get("selectedExistingServer")), project: wholeNumber(get("selectedProject"))}
	if !slices.Contains(onboardingSteps, s.step) {
		s.step = "welcome"
	}
	return s
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (s onboardingState) props() inertia.Props {
	number := func(n *int64) any {
		if n == nil {
			return nil
		}
		return *n
	}
	return inertia.P("step", s.step, "selectedServerType", orNull(s.serverType), "selectedExistingPrivateKey", number(s.key), "privateKeyType", orNull(s.keyType),
		"selectedExistingServer", number(s.server), "selectedProject", number(s.project))
}

// url is the address of the page with this progress.
func (s onboardingState) url(c *webauth.Context) string {
	query := []string{}
	for _, part := range s.props() {
		if part.Value != nil && !(part.Name == "step" && part.Value == "welcome") {
			query = append(query, part.Name+"="+url.QueryEscape(apiwrite.String(part.Value)))
		}
	}
	path := c.Path("onboarding")
	if len(query) > 0 {
		path += "?" + strings.Join(query, "&")
	}
	return path
}

type onboarding struct {
	c     *webauth.Context
	state onboardingState
	// refreshed is true after the check found the server reachable again, which reads the server again in PHP.
	refreshed bool
}

// Onboarding is OnboardingController::show().
func Onboarding(c *webauth.Context) (*webauth.Response, error) {
	if c.Team.Role == "member" {
		return c.Redirect(c.Path("dashboard")), nil
	}
	o := &onboarding{c: c, state: newOnboardingState(func(name string) any { return c.Query(name) })}
	return o.show(nil, nil, false)
}

// OnboardingAction is OnboardingController::action().
func OnboardingAction(c *webauth.Context) (*webauth.Response, error) {
	if c.Team.Role == "member" {
		return c.Redirect(c.Path("dashboard")), nil
	}
	form := c.Form()
	given, _ := form.Get("state").(*apiwrite.Map)
	o := &onboarding{c: c, state: newOnboardingState(func(name string) any {
		if given == nil {
			return nil
		}
		return given.Get(name)
	})}
	switch c.Params["action"] {
	case "explanation":
		if c.Cloud() {
			return o.chooseServerType("remote") // Coolify Cloud has no localhost server.
		}
		o.state.step = "select-server-type"
		return o.next()
	case "skip":
		return o.finish(c.Path("dashboard"))
	case "server-type":
		return o.chooseServerType(form.Text("type"))
	case "existing-private-key":
		return o.chooseKey(form)
	case "private-key-type":
		o.state.step, o.state.keyType, o.state.key = "create-private-key", "own", nil
		if form.Get("type") == "create" {
			o.state.keyType = "create"
		}
		return o.next()
	case "private-key":
		return o.saveKey(form)
	case "server":
		return o.saveServer(form)
	case "validate":
		return o.validate(form)
	case "prerequisites-installed":
		return o.prerequisitesInstalled(form)
	case "check-again":
		return o.checkAgain(form)
	case "existing-project":
		return o.chooseProject(form)
	case "project":
		return o.createProject()
	case "new-resource":
		return o.openNewResource()
	}
	return nil, webauth.NotFound
}

func (o *onboarding) next() (*webauth.Response, error) { return o.c.Redirect(o.state.url(o.c)), nil }

// failed shows the page again with the messages. The address keeps the progress.
func (o *onboarding) failed(message string, errors, validation inertia.Props, keepKeyFields bool) (*webauth.Response, error) {
	if message != "" {
		Toast(o.c, "error", serversetup.EscapeHTML(message))
	}
	o.c.RenderAt(o.state.url(o.c))
	return o.show(errors, validation, keepKeyFields)
}

// ownKey is a private key of the team that the user can change.
func (o *onboarding) ownKey(id *int64) (key *apiwrite.Record, err error) {
	if id == nil {
		return nil, nil
	}
	err = o.c.Write(func(u *apiwrite.Unit) error {
		key, err = u.Load("private_key", "id=$1 AND team_id=$2", *id, o.c.Team.ID)
		return err
	})
	return key, err
}

// server is the server of the progress: the server that runs Coolify, or a server of the team. It is nil without one.
func (o *onboarding) server() (*Server, error) {
	if o.state.server == nil {
		return nil, nil
	}
	id := *o.state.server
	var known bool
	switch {
	case o.state.serverType == "localhost" && id == 0:
		if err := o.c.App.DB.QueryRowContext(o.c, `SELECT EXISTS(SELECT 1 FROM servers WHERE id=0 AND deleted_at IS NULL)`).Scan(&known); err != nil || !known {
			return nil, err
		}
		s, err := Load(o.c, o.c.App.DB, 0)
		if err != nil {
			return nil, err
		}
		return s, s.Authorize(o.c)
	case o.state.serverType == "remote" && id != 0:
		if err := o.c.App.DB.QueryRowContext(o.c, `SELECT EXISTS(SELECT 1 FROM servers WHERE id=$1 AND team_id=$2 AND deleted_at IS NULL)`, id, o.c.Team.ID).Scan(&known); err != nil || !known {
			return nil, err
		}
		return Load(o.c, o.c.App.DB, id)
	}
	return nil, nil
}

// ownServer is authorizedServer().
func (o *onboarding) ownServer() (*Server, error) {
	s, err := o.server()
	if err == nil && s == nil {
		err = webauth.NotFound
	}
	if err == nil {
		err = s.Authorize(o.c)
	}
	return s, err
}

type namedRow struct {
	id   int64
	name string
}

func (o *onboarding) list(query string, args ...any) ([]namedRow, error) {
	rows, err := o.c.App.DB.QueryContext(o.c, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []namedRow
	for rows.Next() {
		var row namedRow
		if err := rows.Scan(&row.id, &row.name); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (o *onboarding) keys() ([]namedRow, error) {
	return o.list(`SELECT id,name FROM private_keys WHERE team_id=$1 AND NOT is_git_related AND id<>0 ORDER BY id`, o.c.Team.ID)
}

func (o *onboarding) projects() ([]namedRow, error) {
	return o.list(`SELECT id,name FROM projects WHERE team_id=$1 ORDER BY LOWER(name),id`, o.c.Team.ID)
}

func rowOptions(rows []namedRow) []inertia.Props {
	out := []inertia.Props{}
	for _, row := range rows {
		out = append(out, inertia.P("value", row.id, "label", row.name))
	}
	return out
}

// newKey is a key pair for the form "Generate with Coolify".
func (o *onboarding) newKey() (any, error) {
	name, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	private, err := sshkeys.Generate(o.c, "ed25519")
	if err != nil {
		return nil, err
	}
	return inertia.P("name", name, "description", "Created by Coolify", "private", private, "public", sshkeys.PublicKey(private)), nil
}

func (o *onboarding) serverProps(s *Server) (any, error) {
	if s == nil {
		return nil, nil
	}
	var public any
	err := o.c.Write(func(u *apiwrite.Unit) error {
		key, err := u.Load("private_key", "id=$1", s.Row.Get("private_key_id"))
		if err == nil && key != nil {
			public = privatekeys.PublicKey(key)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	activity := o.c.Path("onboarding.activity", "uuid", s.UUID, "activity", "0")
	return inertia.P("id", s.ID, "uuid", s.UUID, "name", s.Row.Get("name"), "ip", s.IP, "port", s.Port, "user", s.User, "publicKey", public,
		"stepUrl", o.c.Path("onboarding.validation-step", "uuid", s.UUID), "activityUrl", strings.TrimSuffix(activity, "/0")), nil
}

func (o *onboarding) show(errors, validation inertia.Props, keepKeyFields bool) (*webauth.Response, error) {
	c, state := o.c, o.state
	created, err := o.server()
	if err != nil {
		return nil, err
	}
	shownServer, err := o.serverProps(created)
	if err != nil {
		return nil, err
	}
	var keyID, generated, project any
	keys := []inertia.Props{}
	if state.serverType == "remote" {
		if state.key != nil && *state.key != 0 {
			key, err := o.ownKey(state.key)
			if err != nil {
				return nil, err
			}
			if key != nil {
				keyID = key.ID()
			}
		}
		if state.keyType == "create" && !keepKeyFields {
			if generated, err = o.newKey(); err != nil {
				return nil, err
			}
		}
		rows, err := o.keys()
		if err != nil {
			return nil, err
		}
		keys = rowOptions(rows)
	}
	selected := state.project != nil && *state.project != 0
	if selected {
		rows, err := o.list(`SELECT id,name FROM projects WHERE id=$1 AND team_id=$2`, *state.project, c.Team.ID)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			project = inertia.P("id", rows[0].id, "name", rows[0].name)
		}
	}
	projects := []inertia.Props{}
	if selected && project == nil || state.step == "create-project" {
		rows, err := o.projects()
		if err != nil {
			return nil, err
		}
		projects = rowOptions(rows)
	}
	var providers any
	if c.Team.Admin() && state.step == "select-server-type" {
		if providers, err = o.providers(); err != nil {
			return nil, err
		}
	}
	keyName, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	serverName, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	if validation == nil {
		validation = connection(true, 0, nil)
	}
	if errors == nil {
		errors = inertia.Props{}
	}
	return c.Render("Boarding/Index", inertia.P("title", "Onboarding | Coolify", "state", state.props(), "isCloud", c.Cloud(), "minDockerVersion", "24",
		"defaults", inertia.P("privateKeyName", keyName, "remoteServerName", serverName), "privateKeys", keys, "generatedKey", generated, "createdPrivateKeyId", keyID,
		"createdServer", shownServer, "projects", projects, "createdProject", project, "providers", providers, "teamId", c.Team.ID, "validation", validation, "errors", errors,
		"urls", inertia.P("onboarding", c.Path("onboarding"), "dashboard", c.Path("dashboard"), "actions", c.Path("onboarding.action", "action", "__action__"),
			"hetznerLogo", c.URL("/svgs/hetzner.svg"))))
}

// connection is the state of the server check on the page.
func connection(reachable bool, attempts int64, activityURL any) inertia.Props {
	return inertia.P("serverReachable", reachable, "attempts", attempts, "activityUrl", activityURL)
}

func (o *onboarding) providers() (inertia.Props, error) {
	out := inertia.Props{}
	for _, p := range [][3]string{{"hetzner", "hetzner", "Hetzner"}, {"vultr", "vultr", "Vultr"}, {"digital-ocean", "digitalocean", "DigitalOcean"}, {"hostinger", "hostinger", "Hostinger"}} {
		rows, err := o.c.App.DB.QueryContext(o.c, `SELECT uuid,name,description FROM cloud_provider_tokens WHERE team_id=$1 AND provider=$2 ORDER BY id`, o.c.Team.ID, p[1])
		if err != nil {
			return nil, err
		}
		tokens := []inertia.Props{}
		for rows.Next() {
			var uuid string
			var name, description *string
			if err := rows.Scan(&uuid, &name, &description); err != nil {
				_ = rows.Close()
				return nil, err
			}
			tokens = append(tokens, inertia.P("uuid", uuid, "name", name, "description", description, "url", o.c.Path("server.create.token", "type", p[0], "token_uuid", uuid)))
		}
		if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		out = out.With(p[0], inertia.P("provider", p[1], "label", p[2], "tokens", tokens, "tokenStoreUrl", o.c.Path("server.create.token.store", "type", p[0])))
	}
	return out, nil
}

func (o *onboarding) chooseServerType(kind string) (*webauth.Response, error) {
	o.state.serverType = kind
	switch kind {
	case "localhost":
		o.state.server = new(int64)
		s, err := o.server()
		if err != nil {
			return nil, err
		}
		if s == nil {
			return o.failed("Localhost server is not found. Something went wrong during installation. Please try to reinstall or contact support.", nil, nil, false)
		}
		return o.validate(o.c.Form())
	case "remote":
		keys, err := o.keys()
		if err != nil {
			return nil, err
		}
		// The onboarding always makes a new server, so it selects the first key.
		o.state.step, o.state.key = "private-key", nil
		if len(keys) > 0 {
			o.state.key = &keys[0].id
		}
	}
	return o.next()
}

func (o *onboarding) chooseKey(form apiwrite.Input) (*webauth.Response, error) {
	id := wholeNumber(form.Get("privateKeyId"))
	if id == nil {
		return o.failed("Please select a private key.", nil, nil, false)
	}
	key, err := o.ownKey(id)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, webauth.Missing("PrivateKey")
	}
	o.state.step, o.state.key = "create-server", id
	return o.next()
}

func (o *onboarding) saveKey(form apiwrite.Input) (*webauth.Response, error) {
	if errs := form.Validate(nil, apiwrite.F("privateKeyName", "required|string|max:255"), apiwrite.F("privateKeyDescription", "nullable|string|max:255"),
		apiwrite.F("privateKey", "required|string")); errs.Any() {
		return o.failed("", webaction.InvalidForm{Errors: errs}.First(), nil, true)
	}
	key, err := privatekeys.Store(o.c, form.Get("privateKeyName"), form.Get("privateKeyDescription"), form.Get("privateKey"), o.c.Team.ID)
	if err != nil {
		text, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		return o.failed("", inertia.P("privateKey", "Failed to save private key: "+text), nil, true)
	}
	id := key.ID()
	o.state.step, o.state.key = "create-server", &id
	return o.next()
}

var onboardingMessages = apiwrite.Messages{"remoteServerUser.regex": "The SSH User may only contain letters, numbers, dots, hyphens, and underscores."}

func portRules() apiwrite.FieldRules {
	return apiwrite.F("remoteServerPort", "required|integer|min:1|max:65535")
}

func userRules() apiwrite.FieldRules {
	return apiwrite.F("remoteServerUser", apiwrite.RulesOf("serverUsernameRules()")...)
}

func (o *onboarding) saveServer(form apiwrite.Input) (*webauth.Response, error) {
	if errs := form.Validate(onboardingMessages, apiwrite.F("remoteServerName", "required|string"), apiwrite.F("remoteServerHost", "required", "string", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		portRules(), userRules()); errs.Any() {
		return o.failed("", webaction.InvalidForm{Errors: errs}.First(), nil, false)
	}
	ip, port := remote.NormalizeIP(form.Text("remoteServerHost")), apiwrite.Int(form.Get("remoteServerPort"))
	description, _ := form.Get("remoteServerDescription").(string)
	var used bool
	err := o.c.Write(func(u *apiwrite.Unit) (err error) {
		used, err = servers.EndpointInUse(u, ip, port, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	if used {
		return o.failed("A server with this IP/Domain and SSH port already exists.", nil, nil, false)
	}
	key, err := o.ownKey(o.state.key)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, webauth.Missing("PrivateKey")
	}
	var server *apiwrite.Record
	err = o.c.Write(func(u *apiwrite.Unit) (err error) {
		server, err = u.CreateServerWithinLimit(o.c.Team.ID, apiwrite.M("name", form.Get("remoteServerName"), "ip", ip, "port", port, "user", form.Get("remoteServerUser"),
			"description", orNull(description), "private_key_id", key.ID(), "team_id", o.c.Team.ID))
		return err
	})
	if err != nil {
		return nil, err
	}
	if server == nil {
		return o.failed("You have reached the server limit for your subscription.", nil, nil, false)
	}
	id := server.ID()
	o.state.step, o.state.server = "validate-server", &id
	return o.next()
}

func attemptsOf(form apiwrite.Input) int64 {
	return max(0, min(apiwrite.Int(form.Get("attempts")), maxInstalls))
}

// problem shows an error of the server check. An error that PHP does not show stays an error.
func (o *onboarding) problem(err error, validation inertia.Props) (*webauth.Response, error) {
	text, ok := webaction.Message(err)
	if !ok {
		return nil, err
	}
	return o.failed(text, nil, validation, false)
}

func (o *onboarding) validate(form apiwrite.Input) (*webauth.Response, error) {
	s, err := o.ownServer()
	if err != nil {
		return nil, err
	}
	env, err := webaction.Environment(o.c)
	if err != nil {
		return nil, err
	}
	o.refreshed = !s.Is("is_reachable")
	err = s.throttleValidation(o.c)
	if err == nil {
		var reason string
		if reason, err = env.ValidateConnection(o.c, s.Server); err == nil && reason != "" {
			err = webaction.Refusal(reason)
		}
	}
	if saved := env.UpdateSettings(o.c, s.Server, apiwrite.M("is_reachable", err == nil)); saved != nil {
		return nil, cmp.Or(err, saved)
	}
	if err != nil {
		return o.problem(err, connection(false, attemptsOf(form), nil))
	}
	return o.afterConnection(s, form)
}

func (o *onboarding) prerequisitesInstalled(form apiwrite.Input) (*webauth.Response, error) {
	s, err := o.ownServer()
	if err != nil {
		return nil, err
	}
	if !s.Is("is_reachable") {
		return o.show(nil, nil, false)
	}
	return o.afterConnection(s, form)
}

func (o *onboarding) afterConnection(s *Server, form apiwrite.Input) (*webauth.Response, error) {
	env, err := webaction.Environment(o.c)
	if err != nil {
		return nil, err
	}
	attempts := attemptsOf(form)
	reachable := connection(true, attempts, nil)
	var activity int64
	setup := serversetup.Setup{Env: env, Server: s.Server, Started: func(id int64) { activity = id }}
	missing, err := setup.MissingCommands(o.c)
	if err == nil && len(missing) > 0 {
		if attempts >= maxInstalls {
			err = webaction.Refusal("Prerequisites (" + strings.Join(missing, ", ") + ") could not be installed after 3 attempts. Please install them manually.")
		} else {
			err = setup.InstallCommands(o.c)
		}
		if err == nil {
			o.c.RenderAt(o.state.url(o.c))
			return o.show(nil, connection(true, attempts+1, o.c.Path("onboarding.activity", "uuid", s.UUID, "activity", strconv.FormatInt(activity, 10))), false)
		}
	}
	if err != nil {
		return o.problem(err, reachable)
	}
	usable, err := o.docker(s, setup)
	if err != nil {
		return o.problem(err, reachable)
	}
	if !usable {
		o.state.step = "validate-server"
		return o.failed("Docker not found or old version is installed.", nil, reachable, false)
	}
	projects, err := o.projects()
	if err != nil {
		return nil, err
	}
	o.state.step, o.state.project = "create-project", nil
	if len(projects) > 0 {
		o.state.project = &projects[0].id
	}
	return o.next()
}

// supportedDocker is checkMinimumDockerEngineVersion().
func supportedDocker(version string) bool {
	major, _, _ := strings.Cut(version, ".")
	number, _ := strconv.Atoi(major)
	return number >= 24
}

// docker is ValidateBoardingServer::docker(). usable is false when Docker is missing or too old.
func (o *onboarding) docker(s *Server, setup serversetup.Setup) (usable bool, err error) {
	out, err := setup.Env.Remote.Run(o.c, s.Server.Server, []string{"docker version|head -2|grep -i version| awk '{print $2}'"}, remote.Opts{})
	usable = err == nil && supportedDocker(out.Text)
	if saved := setup.Env.UpdateSettings(o.c, s.Server, apiwrite.M("is_usable", usable)); saved != nil || !usable {
		return usable, cmp.Or(err, saved)
	}
	return true, o.c.Write(func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=$1", s.ID)
		if err != nil || server == nil {
			return err
		}
		proxy := apiwrite.ServerProxy(server)
		if o.refreshed {
			// The loaded record has the default of redirect_enabled, and refresh() takes it as the stored value.
			server.SetComputed("proxy", server.Raw("proxy"))
		}
		proxy.Set("type", "TRAEFIK")
		proxy.Set("status", "exited")
		proxy.Set("last_saved_settings", nil)
		proxy.Set("last_applied_settings", nil)
		if err := server.Set("proxy", proxy); err != nil {
			return err
		}
		return u.Save(server)
	})
}

func (o *onboarding) checkAgain(form apiwrite.Input) (*webauth.Response, error) {
	s, err := o.ownServer()
	if err != nil {
		return nil, err
	}
	if errs := form.Validate(onboardingMessages, portRules(), userRules()); errs.Any() {
		return o.failed("", webaction.InvalidForm{Errors: errs}.First(), connection(false, attemptsOf(form), nil), false)
	}
	err = o.c.Write(func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=$1", s.ID)
		if err != nil || server == nil {
			return err
		}
		if err := server.Fill(apiwrite.M("port", apiwrite.Int(form.Get("remoteServerPort")), "user", form.Get("remoteServerUser"))); err != nil {
			return err
		}
		return u.Save(server)
	})
	if err != nil {
		return nil, err
	}
	return o.validate(form)
}

func (o *onboarding) chooseProject(form apiwrite.Input) (*webauth.Response, error) {
	id := wholeNumber(form.Get("projectId"))
	var rows []namedRow
	if id != nil {
		var err error
		if rows, err = o.list(`SELECT id,name FROM projects WHERE id=$1 AND team_id=$2`, *id, o.c.Team.ID); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return o.failed("Project not found.", nil, nil, false)
	}
	o.state.step, o.state.project = "create-resource", id
	return o.next()
}

func (o *onboarding) createProject() (*webauth.Response, error) {
	var id int64
	err := o.c.Write(func(u *apiwrite.Unit) error {
		project, err := u.Create("project", apiwrite.M("name", "My first project", "team_id", o.c.Team.ID))
		if err == nil {
			id = project.ID()
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	o.state.step, o.state.project = "create-resource", &id
	return o.next()
}

func (o *onboarding) openNewResource() (*webauth.Response, error) {
	s, err := o.ownServer()
	if err != nil {
		return nil, err
	}
	if o.state.project == nil {
		return nil, webauth.Missing("Project")
	}
	var project, environment string
	err = o.c.App.DB.QueryRowContext(o.c, `SELECT p.uuid,COALESCE((SELECT e.uuid FROM environments e WHERE e.project_id=p.id ORDER BY e.id LIMIT 1),'') FROM projects p WHERE p.id=$1 AND p.team_id=$2`,
		*o.state.project, o.c.Team.ID).Scan(&project, &environment)
	if webaction.IsMissing(err) {
		return nil, webauth.Missing("Project")
	}
	if err != nil {
		return nil, err
	}
	if environment == "" {
		return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: `Attempt to read property "uuid" on null`}
	}
	return o.finish(o.c.Path("project.resource.create", "project_uuid", project, "environment_uuid", environment) + "?server=" + strconv.FormatInt(s.ID, 10))
}

// finish is FinishBoarding: the team no longer opens the onboarding.
func (o *onboarding) finish(location string) (*webauth.Response, error) {
	err := o.c.Write(func(u *apiwrite.Unit) error {
		team, err := u.Load("team", "id=$1", o.c.Team.ID)
		if err != nil {
			return err
		}
		if err := team.Set("show_boarding", false); err != nil {
			return err
		}
		return u.Save(team)
	})
	if err != nil {
		return nil, err
	}
	return o.c.Redirect(location), o.c.RefreshTeam()
}

// OnboardingValidationStep is ShowValidationStep for the route of the first setup, which has the server in another parameter.
func OnboardingValidationStep(c *webauth.Context) (*webauth.Response, error) {
	c.Params["server_uuid"] = c.Params["uuid"]
	return ShowValidationStep(c)
}

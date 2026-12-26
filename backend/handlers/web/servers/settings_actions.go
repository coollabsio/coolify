package servers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/cloudtokens"
	"app/internal/inertia"
	"app/internal/jobs/ops"
	"app/internal/logdrain"
	"app/internal/phpvalue"
	"app/internal/privatekeys"
	"app/internal/serversetup"
	"app/internal/serverstate"
	"app/internal/webaction"
	"app/internal/webauth"
)

// pick takes the scalar values of the form fields in the order of PHP.
func pick(c *webauth.Context, names []string) apiwrite.Input {
	in, out := c.Form(), apiwrite.M()
	for _, name := range names {
		out.Set(name, scalar(in, name))
	}
	return apiwrite.Input{Map: out}
}

// props gives the values back to the form.
func props(in apiwrite.Input) inertia.Props {
	out := inertia.Props{}
	for _, name := range in.Keys() {
		out = append(out, inertia.Prop{Name: name, Value: in.Get(name)})
	}
	return out
}

// SwarmUpdate is ServerSwarmController::update().
func SwarmUpdate(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("isSwarmManager", "required", "boolean"), apiwrite.F("isSwarmWorker", "required", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	manager, worker := in.Boolean("isSwarmManager", false), in.Boolean("isSwarmWorker", false)
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		uses, err := teamUsesSwarm(c, s.TeamID)
		if err != nil {
			return err
		}
		if !uses {
			return webaction.Refusal("Docker Swarm is deprecated and cannot be enabled for new teams.")
		}
		if err := settings.Fill(apiwrite.M("is_swarm_manager", manager, "is_swarm_worker", worker)); err != nil {
			return err
		}
		_, err = saveSettings(u, server, settings, "ui.server.settings_updated")
		return err
	})
	var form inertia.Props
	if err != nil {
		if !flashFailure(c, err) {
			return nil, err
		}
		form = inertia.P("isSwarmManager", manager, "isSwarmWorker", worker)
	} else {
		Toast(c, "success", "Swarm settings updated.")
	}
	RenderAs(c, s, "server.swarm")
	return swarmPage(c, form)
}

// AdvancedUpdate is ServerAdvancedController::update().
func AdvancedUpdate(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	var names []string
	for _, field := range advancedFields {
		names = append(names, field.name)
	}
	in := pick(c, names)
	form := props(in)
	invalidCron := false
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if err := webaction.Validate(in, nil,
			apiwrite.F("serverDiskUsageCheckFrequency", "string"),
			apiwrite.F("serverDiskUsageNotificationThreshold", "required", "integer", "min:1", "max:99"),
			apiwrite.F("serverDiskUsageNotificationIntervalHours", "required", "integer", "min:1", "max:720"),
			apiwrite.F("concurrentBuilds", "required", "integer", "min:1"),
			apiwrite.F("dynamicTimeout", "required", "integer", "min:1"),
			apiwrite.F("deploymentQueueLimit", "required", "integer", "min:1"),
			apiwrite.F("backupCompressionCpuPercentage", "required", "integer", "in:25,50,75,100")); err != nil {
			return err
		}
		if !apiwrite.ValidateCron(in.Text("serverDiskUsageCheckFrequency")) {
			invalidCron = true
			return webaction.Refusal("Invalid Cron / Human expression for Disk Usage Check Frequency.")
		}
		for _, field := range advancedFields {
			if err := settings.Set(field.column, in.Get(field.name)); err != nil {
				return err
			}
		}
		_, err := saveSettings(u, server, settings, "ui.server.settings_updated")
		return err
	})
	var messages inertia.Props
	if err != nil {
		if !flashFailure(c, err) {
			return nil, err
		}
		var invalid webaction.InvalidForm
		if errors.As(err, &invalid) {
			messages = webaction.FirstMessages(invalid.Errors)
		}
		if invalidCron {
			form = form.With(advancedFields[0].name, s.Settings.Get(advancedFields[0].column))
		}
	} else {
		form = nil
		Toast(c, "success", "Server updated.")
	}
	RenderAs(c, s, "server.advanced")
	return advancedPage(c, form, messages)
}

// keyAnswer shows the private key page with a toast.
func keyAnswer(c *webauth.Context, s *Server, kind, html string) (*webauth.Response, error) {
	Toast(c, kind, html)
	RenderAs(c, s, "server.private-key")
	return privateKeyPage(c, nil)
}

func keyFailure(c *webauth.Context, s *Server, err error) (*webauth.Response, error) {
	text, ok := webaction.Escaped(err)
	if !ok {
		return nil, err
	}
	return keyAnswer(c, s, "error", text)
}

// unreachable is SetServerPrivateKey::unreachableMessage().
func unreachable(problem string) error {
	return webaction.RefusedHTML(`Server is not reachable.<br><br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help.<br><br>Error: ` + serversetup.EscapeHTML(problem))
}

// KeyUse is ServerPrivateKeyController::use().
func KeyUse(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	key, valid := integer(c.Form().Get("privateKeyId"))
	var owned bool
	if valid {
		if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM private_keys WHERE id=$1 AND team_id=$2)`, key, s.TeamID).Scan(&owned); err != nil {
			return nil, err
		}
	}
	if !owned {
		return keyAnswer(c, s, "error", "You are not allowed to use this private key.")
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		return keyAnswer(c, s, "error", "The private key of a transferred server cannot be changed.")
	}
	if err := s.throttleValidation(c); err != nil {
		return keyFailure(c, s, err)
	}
	if err := s.setKey(c, key); err != nil {
		return keyFailure(c, s, err)
	}
	return keyAnswer(c, s, "success", "Private key updated successfully.")
}

// setKey is SetServerPrivateKey: the server keeps its old key when the new one cannot connect.
func (s *Server) setKey(c *webauth.Context, key int64) error {
	env, err := webaction.Environment(c)
	if err != nil {
		return err
	}
	problem, err := env.TryKey(c, s.Server, key)
	if err != nil {
		return err
	}
	if problem != "" {
		if _, err := env.ValidateConnection(c, s.Server); err != nil {
			return err
		}
		return unreachable(problem)
	}
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Set("private_key_id", key); err != nil {
			return err
		}
		return u.Save(server)
	})
}

// KeyCheck is ServerPrivateKeyController::check().
func KeyCheck(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.checkConnection(c); err != nil {
		return keyFailure(c, s, err)
	}
	return keyAnswer(c, s, "success", "Server is reachable.")
}

// checkConnection is CheckServerConnection.
func (s *Server) checkConnection(c *webauth.Context) error {
	if err := s.Authorize(c); err != nil {
		return err
	}
	if err := s.throttleValidation(c); err != nil {
		return err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return err
	}
	problem, err := env.ValidateConnection(c, s.Server)
	if err == nil && problem != "" {
		err = unreachable(problem)
	}
	return err
}

// KeyGenerate is ServerPrivateKeyController::generate().
func KeyGenerate(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !c.Team.Admin() || !s.Admin(c) {
		return keyFailure(c, s, webauth.Forbidden)
	}
	kind, _ := c.Input["type"].(string)
	key, err := privatekeys.Generate(c, kind, s.TeamID)
	if err != nil {
		return keyFailure(c, s, err)
	}
	c.Flash("copyPublicKey", privatekeys.PublicKey(key))
	return keyAnswer(c, s, "success", "Private key created successfully.")
}

func canCreateKey(c *webauth.Context) error {
	if _, err := Find(c, c.Params["server_uuid"]); err != nil {
		return err
	}
	allowed, err := canCreateAnyResource(c)
	if err == nil && !allowed {
		err = webauth.Forbidden
	}
	return err
}

// KeyInspect is ServerPrivateKeyController::inspect().
func KeyInspect(c *webauth.Context) (*webauth.Response, error) {
	if err := canCreateKey(c); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, privatekeys.Inspect(c.Form().Get("value")))
}

const switchedTeam = webaction.Refusal("You switched to another team after this page was opened. Nothing was created. Reload the page and try again.")

// openedForTeam checks that the form was opened for the current team.
func openedForTeam(c *webauth.Context) error {
	if team := apiwrite.Int(apiwrite.String(c.Form().Get("teamId"))); team != c.Team.ID {
		return switchedTeam
	}
	return nil
}

// KeyStore is ServerPrivateKeyController::store().
func KeyStore(c *webauth.Context) (*webauth.Response, error) {
	if err := canCreateKey(c); err != nil {
		return nil, err
	}
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := privatekeys.Input(c)
	if errs := privatekeys.Check(in); errs.Any() {
		RenderAs(c, s, "server.private-key")
		return privateKeyPage(c, webaction.FirstMessages(errs))
	}
	if !c.Team.Admin() {
		return keyFailure(c, s, webauth.Forbidden)
	}
	if err := openedForTeam(c); err != nil {
		return keyFailure(c, s, err)
	}
	if _, err := privatekeys.Create(c, in, c.Team.ID); err != nil {
		return keyFailure(c, s, err)
	}
	return c.Redirect(c.Path("security.private-key.index")), nil
}

// tokenAnswer shows the cloud token page.
func tokenAnswer(c *webauth.Context, s *Server, errors inertia.Props) (*webauth.Response, error) {
	RenderAs(c, s, "server.cloud-provider-token")
	return cloudTokenPage(c, errors)
}

// cloudToken reads a token of the team of the server.
func (s *Server) cloudToken(c *webauth.Context, id int64) (token *apiwrite.Record, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		token, err = u.Load("cloud_provider_token", "id=$1 AND team_id=$2", id, s.TeamID)
		return err
	})
	return token, err
}

func (s *Server) auditToken(c *webauth.Context, event string, token *apiwrite.Record, more ...any) error {
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		return u.Audit(event, AuditContext(server, append([]any{"cloud_token_uuid", token.UUID(), "cloud_token_name", token.Get("name"), "provider", token.Get("provider")}, more...)...))
	})
}

// TokenValidate is ServerCloudProviderTokenController::validateToken().
func TokenValidate(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err == nil {
		err = s.Authorize(c)
	}
	if err != nil {
		return nil, err
	}
	_, name, _ := s.provider()
	var token *apiwrite.Record
	if id, linked := s.Row.Get("cloud_provider_token_id").(int64); linked {
		// The relation has no check of the team.
		err = c.Write(func(u *apiwrite.Unit) error {
			token, err = u.Load("cloud_provider_token", "id=$1", id)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if token == nil {
		Toast(c, "error", "No "+name+" token is associated with this server.")
		return tokenAnswer(c, s, nil)
	}
	response, err := c.App.Write.HTTP.Do(c, cloudtokens.Request(token.Text("provider"), token.Text("token")))
	if err != nil {
		Toast(c, "error", serversetup.EscapeHTML(err.Error()))
		return tokenAnswer(c, s, nil)
	}
	if err := s.auditToken(c, "ui.server.cloud_token_validated", token, "valid", response.Successful()); err != nil {
		return nil, err
	}
	if response.Successful() {
		Toast(c, "success", name+" token is valid and working.")
	} else {
		Toast(c, "error", name+" token is invalid or has insufficient permissions.")
	}
	return tokenAnswer(c, s, nil)
}

// machineChecks are the requests that prove that a token can read the machine of the server.
var machineChecks = []struct{ column, url, problem string }{
	{"hetzner_server_id", "https://api.hetzner.cloud/v1/servers/", "This token cannot access this server. It may belong to a different Hetzner project."},
	{"vultr_instance_id", "https://api.vultr.com/v2/instances/", "This token cannot access this instance. It may belong to a different Vultr account."},
	{"digitalocean_droplet_id", "https://api.digitalocean.com/v2/droplets/", "This token cannot access this droplet. It may belong to a different DigitalOcean account."},
	{"hostinger_virtual_machine_id", "https://developers.hostinger.com/api/vps/v1/virtual-machines/", "This token cannot access this VPS. It may belong to a different Hostinger account."},
}

// refusesToken is AssignServerCloudProviderToken::validateTokenForServer(). It gives the reason, or "".
func (s *Server) refusesToken(c *webauth.Context, token *apiwrite.Record) (string, error) {
	request := cloudtokens.Request(token.Text("provider"), token.Text("token"))
	response, err := c.App.Write.HTTP.Do(c, request)
	if err != nil {
		return "Failed to validate token: " + err.Error(), c.Err()
	}
	if !response.Successful() {
		return "This token is invalid or has insufficient permissions.", nil
	}
	for _, check := range machineChecks {
		id := s.Row.Get(check.column)
		if !apiwrite.Bool(id) {
			continue
		}
		request.URL, request.Header = check.url+apiwrite.String(id), nil
		if check.column == "hostinger_virtual_machine_id" {
			request.Header = map[string]string{"Accept": "application/json"}
		}
		if response, err = c.App.Write.HTTP.Do(c, request); err != nil {
			return "Failed to validate token: " + err.Error(), c.Err()
		}
		if !response.Successful() {
			return check.problem, nil
		}
	}
	return "", nil
}

// TokenUse is ServerCloudProviderTokenController::useToken().
func TokenUse(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	var token *apiwrite.Record
	if id, valid := integer(c.Form().Get("tokenId")); valid {
		if token, err = s.cloudToken(c, id); err != nil {
			return nil, err
		}
	}
	if token == nil {
		Toast(c, "error", "You are not allowed to use this token.")
		return tokenAnswer(c, s, nil)
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	_, name, _ := s.provider()
	problem, err := s.refusesToken(c, token)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		Toast(c, "error", serversetup.EscapeHTML(problem))
		return tokenAnswer(c, s, nil)
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Set("cloud_provider_token_id", token.ID()); err != nil {
			return err
		}
		return u.Save(server)
	})
	if err == nil {
		err = s.auditToken(c, "ui.server.cloud_token_assigned", token)
	}
	if err != nil {
		return nil, err
	}
	Toast(c, "success", name+" token updated successfully.")
	return tokenAnswer(c, s, nil)
}

// TokenStore is ServerCloudProviderTokenController::storeToken().
func TokenStore(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	provider, _, _ := s.provider()
	form := c.Form()
	in := apiwrite.Input{Map: apiwrite.M("provider", provider, "token", form.Get("token"), "name", form.Get("name"), "description", form.Get("description"))}
	if errs := cloudtokens.Check(in); errs.Any() {
		return tokenAnswer(c, s, webaction.FirstMessages(errs))
	}
	var token *apiwrite.Record
	if err = openedForTeam(c); err == nil {
		token, err = cloudtokens.Create(c, in, c.Team.ID)
	}
	switch {
	case err != nil:
		if !flashFailure(c, err) {
			return nil, err
		}
	case token == nil:
		Toast(c, "error", "Invalid API token. Please check your token and try again.")
	default:
		c.Flash("tokenAdded", token.ID())
		Toast(c, "success", "Cloud provider token added successfully.")
	}
	return tokenAnswer(c, s, nil)
}

// logDrainInput has the fields of all drains as the browser sent them, and the drain that the form shows.
func logDrainInput(c *webauth.Context) (form inertia.Props, config *apiwrite.Map, selected string) {
	in := c.Form()
	sent := in.Child("logDrainConfig")
	config = apiwrite.M()
	shown := inertia.P()
	for _, drain := range logDrainFields {
		values := apiwrite.M()
		var fields inertia.Props
		for _, field := range drain.fields {
			var value any
			if from := sent.Child(string(drain.kind)); from != nil {
				if text := apiwrite.String(scalar(apiwrite.Input{Map: from}, field.key)); text != "" {
					value = text
				}
			}
			values.Set(field.key, value)
			fields = append(fields, inertia.Prop{Name: field.key, Value: value})
		}
		config.Set(string(drain.kind), values)
		shown = append(shown, inertia.Prop{Name: string(drain.kind), Value: fields})
	}
	selected = string(logdrain.NewRelic)
	if kind := logdrain.Type(apiwrite.String(scalar(in, "selectedLogDrainType"))); kind.Label() != "" {
		selected = string(kind)
	}
	return inertia.P("selectedLogDrainType", selected, "logDrainConfig", shown), config, selected
}

// validateLogDrains is SaveServerLogDrains::validateConfig(). The fields of required must be filled.
func validateLogDrains(config *apiwrite.Map, required logdrain.Type) error {
	messages := apiwrite.Messages{}
	rules := map[string]apiwrite.FieldRules{}
	for _, field := range logdrain.Fields {
		name := "logDrainConfig." + string(field.Type) + "." + field.Key
		presence := "nullable"
		if field.Type == required && field.Required {
			presence = "required"
		}
		messages["attributes."+name] = field.Label
		rules[name] = apiwrite.F(name, append([]any{presence}, field.Rules...)...)
	}
	var ordered []apiwrite.FieldRules
	for _, drain := range logDrainFields {
		for _, field := range drain.fields {
			ordered = append(ordered, rules["logDrainConfig."+string(drain.kind)+"."+field.key])
		}
	}
	return webaction.Validate(apiwrite.Input{Map: apiwrite.M("logDrainConfig", config)}, messages, ordered...)
}

// storedLogDrains leaves out the empty fields. It gives nil without any value.
func storedLogDrains(config *apiwrite.Map) any {
	stored := apiwrite.M()
	for _, kind := range config.Keys() {
		values := apiwrite.M()
		for _, key := range config.Child(kind).Keys() {
			if value := config.Child(kind).Get(key); !apiwrite.Blank(value) {
				values.Set(key, value)
			}
		}
		if values.Len() > 0 {
			stored.Set(kind, values)
		}
	}
	if stored.Len() == 0 {
		return nil
	}
	return stored
}

func logDrainAnswer(c *webauth.Context, s *Server, form inertia.Props, err error, selected string) (*webauth.Response, error) {
	var messages inertia.Props
	if err != nil {
		if !flashFailure(c, err) {
			return nil, err
		}
		var invalid webaction.InvalidForm
		if errors.As(err, &invalid) {
			messages = webaction.FirstMessages(invalid.Errors)
		}
	}
	RenderAs(c, s, "server.log-drains")
	return logDrainsPage(c, form, messages, selected)
}

// LogDrainsSubmit is ServerLogDrainsController::submit().
func LogDrainsSubmit(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	form, config, selected := logDrainInput(c)
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if err := validateLogDrains(config, ""); err != nil {
			return err
		}
		if err := settings.Set("logdrain_config", storedLogDrains(config)); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		return u.Audit("ui.server.log_drain.updated", AuditContext(server, "provider", nil))
	})
	if err == nil {
		form = nil
		Toast(c, "success", "Settings saved.")
	}
	return logDrainAnswer(c, s, form, err, selected)
}

// LogDrainsToggle is ServerLogDrainsController::instant().
func LogDrainsToggle(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	form, config, selected := logDrainInput(c)
	kind := logdrain.Type(selected)
	if sent, isText := c.Input["type"].(string); isText {
		kind = logdrain.Type(sent)
	}
	success := "Log drain service started."
	switch {
	case !s.Admin(c):
		err = webauth.Forbidden
	case kind.Label() == "":
		err = webaction.Refusal("Unknown log drain type.")
	case s.LogDrain.String == string(kind):
		success = "Log drain service stopped."
		err = s.switchLogDrain(c, nil, nil, "ui.server.log_drain.disabled", kind, logdrain.Stop)
	default:
		if err = validateLogDrains(config, kind); err == nil {
			err = s.switchLogDrain(c, string(kind), config, "ui.server.log_drain.enabled", kind, logdrain.Start)
		}
	}
	var invalid webaction.InvalidForm
	if !errors.As(err, &invalid) {
		form = nil
	}
	if err == nil {
		Toast(c, "success", success)
	}
	return logDrainAnswer(c, s, form, err, selected)
}

// switchLogDrain saves the log drain type, and the fields of every type unless config is nil, and applies it on the
// server. A server that refuses it keeps the previous type.
func (s *Server) switchLogDrain(c *webauth.Context, value any, config *apiwrite.Map, event string, kind logdrain.Type, apply func(context.Context, *serverstate.Env, *serverstate.Server) error) error {
	err := s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := settings.Set("logdrain_type", value); err != nil {
			return err
		}
		if config != nil {
			if err := settings.Set("logdrain_config", storedLogDrains(config)); err != nil {
				return err
			}
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		return u.Audit(event, AuditContext(server, "provider", string(kind)))
	})
	if err != nil {
		return err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return err
	}
	changed, err := s.reload(c)
	if err != nil {
		return err
	}
	if err := apply(c, env, changed.Server); err != nil {
		var previous any
		if s.LogDrain.Valid {
			previous = s.LogDrain.String
		}
		return errors.Join(err, s.Change(c, func(u *apiwrite.Unit, _, settings *apiwrite.Record) error {
			if err := settings.Set("logdrain_type", previous); err != nil {
				return err
			}
			return u.Save(settings)
		}))
	}
	return nil
}

// metricsInput has the fields of the metrics form.
func metricsInput(c *webauth.Context) apiwrite.Input {
	var names []string
	for _, field := range metricsFields {
		names = append(names, field.name)
	}
	return pick(c, names)
}

func metricsAnswer(c *webauth.Context, s *Server, form inertia.Props, err error, success string) (*webauth.Response, error) {
	if err == nil {
		form = nil
		Toast(c, "success", success)
	} else if !flashFailure(c, err) {
		return nil, err
	}
	RenderAs(c, s, "server.metrics")
	return metricsPage(c, form)
}

// MetricsSave is ServerMetricsController::save().
func MetricsSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := metricsInput(c)
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if err := webaction.Validate(in, nil, apiwrite.F(metricsFields[0].name, "required", "integer", "min:1"), apiwrite.F(metricsFields[1].name, "required", "integer", "min:1"),
			apiwrite.F(metricsFields[2].name, "required", "integer", "min:10")); err != nil {
			return err
		}
		for _, field := range metricsFields {
			if err := settings.Set(field.column, in.Get(field.name)); err != nil {
				return err
			}
		}
		_, err := saveSettings(u, server, settings, "ui.server.sentinel.updated")
		return err
	})
	return metricsAnswer(c, s, props(in), err, "Metrics settings updated. Restarting Sentinel.")
}

// MetricsToggle is ServerMetricsController::toggle().
func MetricsToggle(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	enable, success := !s.Is("is_metrics_enabled"), "Metrics enabled. Starting Sentinel."
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if reason := s.sentinelUnavailable(); enable && reason != "" {
			return webaction.Refusal(reason)
		}
		if err := settings.Set("is_metrics_enabled", enable); err != nil {
			return err
		}
		if err := u.SaveQuietly(settings); err != nil {
			return err
		}
		if err := u.Audit("ui.server.sentinel.updated", AuditContext(server, "changed_fields", []string{"is_metrics_enabled"})); err != nil {
			return err
		}
		if enable {
			return nil
		}
		// Without metrics, Sentinel has no reason to run on a build server where it is off.
		if s.IsBuild() && !s.BuildSentinel {
			success = "Metrics disabled. Sentinel stopped, as Sentinel is off on this build server."
			if err := settings.Set("is_sentinel_enabled", false); err != nil {
				return err
			}
			return u.Save(settings)
		}
		success = "Metrics disabled. Restarting Sentinel."
		u.RestartSentinel(s.ID)
		return nil
	})
	if err == nil && enable {
		var env *serverstate.Env
		if env, err = webaction.Environment(c); err != nil {
			return nil, err
		}
		err = ops.StartSentinel(c, dependencies(c), env, s.ID, true)
	}
	return metricsAnswer(c, s, nil, err, success)
}

// integer is filter_var($value, FILTER_VALIDATE_INT) of a form value.
func integer(value any) (int64, bool) {
	text := phpvalue.Trim(apiwrite.String(value))
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != text && !slices.Contains([]string{"+" + strconv.FormatInt(n, 10), "-0"}, text) {
		return 0, false
	}
	return n, true
}

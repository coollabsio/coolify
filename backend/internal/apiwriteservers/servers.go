// Package apiwriteservers ports the write actions of ServersController and
// DestinationsController.
package apiwriteservers

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/servers"
)

const invalidHostKey = `The SSH host key must contain public key lines ("type base64") or known_hosts lines.`

var (
	createFields = strings.Fields("name description ip port user private_key_uuid server_role is_build_server instant_validate proxy_type ssh_host_key")
	updateFields = strings.Fields(`name description ip port user private_key_uuid server_role is_build_server instant_validate proxy_type
 concurrent_builds dynamic_timeout deployment_queue_limit server_disk_usage_notification_threshold server_disk_usage_check_frequency
 server_disk_usage_notification_interval_hours connection_timeout is_terminal_enabled wildcard_domain public_ipv4 public_ipv6 server_timezone
 backup_compression_cpu_percentage`)
	advancedFields = strings.Fields(`concurrent_builds dynamic_timeout deployment_queue_limit server_disk_usage_notification_threshold
 server_disk_usage_check_frequency server_disk_usage_notification_interval_hours connection_timeout server_timezone backup_compression_cpu_percentage`)
)

func messages() apiwrite.Messages {
	all := apiwrite.Messages{}
	for _, call := range []string{"serverUsernameMessages()", "combinedMessages()"} {
		for key, message := range apiwrite.MessagesOf(call) {
			all[key] = message
		}
	}
	all["name.not_regex"] = "The name must not contain control characters such as new lines."
	all["server_timezone.timezone"] = "The server_timezone must be a valid timezone."
	return apiwrite.APIMessages(all)
}

// connectionRules are the rules that create and update share. ip is "required" or "nullable".
func connectionRules(ip string) []apiwrite.FieldRules {
	key := "string|" + ip
	return []apiwrite.FieldRules{
		// The server name goes into one-line config files on the server.
		apiwrite.F("name", append([]any{`not_regex:/[\x00-\x1F\x7F]/`}, apiwrite.RulesOf("nameRules(required: false, nullable: false)")...)...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("ip", "string", ip, apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("port", "integer|nullable|between:1,65535"),
		apiwrite.F("private_key_uuid", key),
		apiwrite.F("user", apiwrite.RulesOf("serverUsernameRules(required: false)")...),
		apiwrite.F("server_role", "string|nullable|in:deployment,build,both"),
		apiwrite.F("is_build_server", "boolean|nullable"),
		apiwrite.F("instant_validate", "boolean|nullable"),
		apiwrite.F("proxy_type", "string|nullable"),
	}
}

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(messages(), append(connectionRules("required"), apiwrite.F("ssh_host_key", "string|nullable|max:16384"))...)
	hostKey := hostKeyOf(in, errs)
	if errs.Extra(in, createFields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	name := in.Get("name")
	if !apiwrite.Bool(name) {
		if name, err = apiwrite.RandomName(); err != nil {
			return nil, err
		}
	}
	user, port := any("root"), any(int64(22))
	if in.Filled("user") {
		user = in.Get("user")
	}
	if in.Get("port") != nil {
		port = in.Get("port")
	}
	if err := roleConflict(in); err != nil {
		return nil, err
	}
	role := "both"
	if in.Filled("server_role") {
		role = in.Text("server_role")
	} else if in.Filled("is_build_server") && in.Boolean("is_build_server", false) {
		role = "build"
	}
	proxyType := "TRAEFIK"
	if apiwrite.Bool(in.Get("proxy_type")) {
		if proxyType = strings.ToUpper(in.Text("proxy_type")); !servers.ValidProxyType(proxyType) {
			return nil, apiwrite.FailMessage(422, "Invalid proxy type.")
		}
	}
	team := c.P.TeamID
	key, err := privateKey(c, in.Text("private_key_uuid"))
	if err != nil {
		return nil, err
	}
	if err := endpointFree(c, in.Text("ip"), apiwrite.Int(port), nil); err != nil {
		return nil, err
	}
	validate := apiwrite.Bool(in.Get("instant_validate"))
	if validate {
		if reply, err := servers.ThrottleValidation(c.Unit, team, in.Text("ip")); reply != nil || err != nil {
			return reply, err
		}
	}
	server, err := c.CreateServerWithinLimit(team, apiwrite.M("name", name, "description", in.Get("description"), "ip", in.Get("ip"),
		"port", port, "user", user, "private_key_id", key.ID(), "team_id", team))
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, apiwrite.FailMessage(400, "Server limit reached for your subscription.")
	}
	proxy := apiwrite.ServerProxy(server)
	proxy.Set("type", proxyType)
	proxy.Set("status", "exited")
	if err := server.Set("proxy", proxy); err != nil {
		return nil, err
	}
	if err := c.Save(server); err != nil {
		return nil, err
	}
	if err := updateSettings(c, server, apiwrite.M("server_role", role, "is_build_server", role == "build")); err != nil {
		return nil, err
	}
	if hostKey != "" {
		settings, err := c.ServerSettings(server.ID())
		if err != nil {
			return nil, err
		}
		if err := setHostKey(c, settings, hostKey); err != nil {
			return nil, err
		}
	}
	if validate {
		startValidation(c, server)
	}
	if err := c.Audit("api.server.created", apiwrite.M("team_id", team, "server_uuid", server.UUID(), "server_name", server.Get("name"),
		"ip", server.Get("ip"), "server_role", role)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", server.UUID()))
}

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(messages(), append(connectionRules("nullable"),
		apiwrite.F("concurrent_builds", "integer|min:1"),
		apiwrite.F("dynamic_timeout", "integer|min:1"),
		apiwrite.F("deployment_queue_limit", "integer|min:1"),
		apiwrite.F("server_disk_usage_notification_threshold", "integer|min:1|max:100"),
		apiwrite.F("server_disk_usage_check_frequency", "string"),
		apiwrite.F("server_disk_usage_notification_interval_hours", "integer|min:1|max:720"),
		apiwrite.F("connection_timeout", "integer|min:1|max:300"),
		apiwrite.F("is_terminal_enabled", "boolean|nullable"),
		apiwrite.F("wildcard_domain", "nullable|url"),
		apiwrite.F("public_ipv4", "nullable|ipv4"),
		apiwrite.F("public_ipv6", "nullable|ipv6"),
		apiwrite.F("server_timezone", "bail|filled|string|timezone"),
		apiwrite.F("backup_compression_cpu_percentage", "integer|in:25,50,75,100"),
	)...).Extra(in, updateFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	resource, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", resource); err != nil {
		return nil, err
	}
	server, team := resource.Record, c.P.TeamID
	currentKey, err := keyUUID(c, server)
	if err != nil {
		return nil, err
	}
	if apiwrite.TransferredAway(server) {
		if errs := transferredChanges(in, server, currentKey); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
	}
	ip, port := apiwrite.String(server.Raw("ip")), apiwrite.ServerPort(server)
	if in.Filled("ip") {
		ip = in.Text("ip")
	}
	if in.Filled("port") {
		port = apiwrite.Int(in.Get("port"))
	}
	moved := remote.NormalizeIP(ip) != remote.NormalizeIP(apiwrite.String(server.Raw("ip"))) || port != apiwrite.ServerPort(server)
	newKey := in.Filled("private_key_uuid") && in.Text("private_key_uuid") != currentKey
	if (moved || newKey) && !c.P.Allows("write", "", "", "") {
		return nil, apiwrite.FailMessage(403, "Changing the IP address, SSH port, or private key of a server needs write access on the whole team.")
	}
	if moved {
		id := server.ID()
		if err := endpointFree(c, ip, port, &id); err != nil {
			return nil, err
		}
	}
	validate := apiwrite.Bool(in.Get("instant_validate"))
	if validate {
		address := in.Get("ip")
		if address == nil {
			address = apiwrite.ServerIP(server)
		}
		if reply, err := servers.ThrottleValidation(c.Unit, team, apiwrite.String(address)); reply != nil || err != nil {
			return reply, err
		}
	}
	proxyType := in.Text("proxy_type")
	if apiwrite.Bool(proxyType) && !servers.ValidProxyType(proxyType) {
		return nil, apiwrite.FailMessage(422, "Invalid proxy type.")
	}
	changes := in.Only("name", "description", "ip", "port", "user")
	if in.Filled("private_key_uuid") {
		key, err := privateKey(c, in.Text("private_key_uuid"))
		if err != nil {
			return nil, err
		}
		changes.Set("private_key_id", key.ID())
		c.KeepServerKey(server)
	}
	if in.Has("server_disk_usage_check_frequency") && !apiwrite.ValidateCron(in.Text("server_disk_usage_check_frequency")) {
		return nil, apiwrite.InvalidField("server_disk_usage_check_frequency", "Invalid Cron / Human expression for Disk Usage Check Frequency.")
	}
	if err := roleConflict(in); err != nil {
		return nil, err
	}
	settings, err := c.ServerSettings(server.ID())
	if err != nil {
		return nil, err
	}
	isBuild := apiwrite.ServerRole(settings) == "build"
	role := ""
	if in.Filled("server_role") {
		role = in.Text("server_role")
	} else if in.Filled("is_build_server") {
		// The deprecated flag: true makes a build-only server, and false turns only such a server back.
		if in.Boolean("is_build_server", false) {
			role = "build"
		} else if isBuild {
			role = "both"
		}
	}
	if role == "build" && !isBuild {
		empty, err := servers.IsEmpty(c.Unit, server.ID(), &c.P)
		if err != nil {
			return nil, err
		}
		if !empty {
			return nil, apiwrite.InvalidField("server_role", "A server with existing resources cannot be configured as build only.")
		}
	}
	if role == "deployment" {
		runners, err := c.Exists("github_runner_configs WHERE server_id=$1 AND is_enabled", server.ID())
		if err != nil {
			return nil, err
		}
		if runners {
			return nil, apiwrite.InvalidField("server_role", "Disable the GitHub runners before you set this server to deployments only.")
		}
	}
	newProxy := apiwrite.Bool(proxyType) && !strings.EqualFold(proxyType, servers.ProxyType(server))
	if newProxy {
		if err := needsDeploy(c, "Changing the proxy type starts the new proxy on the server, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}

	if err := server.Fill(changes.Map); err != nil {
		return nil, err
	}
	if err := c.Save(server); err != nil {
		return nil, err
	}
	// The events of the server can write to the settings row.
	if err := c.Refresh(settings); err != nil {
		return nil, err
	}
	if role != "" {
		// Through the model: its events turn Sentinel off on a build server.
		if err := save(c, settings, apiwrite.M("server_role", role, "is_build_server", role == "build")); err != nil {
			return nil, err
		}
	}
	if in.Has("is_terminal_enabled") {
		if err := updateSettings(c, server, apiwrite.M("is_terminal_enabled", in.Boolean("is_terminal_enabled", false))); err != nil {
			return nil, err
		}
	}
	if advanced := in.Only(advancedFields...); advanced.Len() > 0 {
		values := apiwrite.M()
		for _, field := range advanced.Keys() {
			if value := advanced.Get(field); value != nil {
				values.Set(field, value)
			}
		}
		if err := updateSettings(c, server, values); err != nil {
			return nil, err
		}
	}
	if in.Has("wildcard_domain") {
		if err := updateSettings(c, server, apiwrite.M("wildcard_domain", in.Get("wildcard_domain"))); err != nil {
			return nil, err
		}
	}
	if addresses := in.Only("public_ipv4", "public_ipv6"); addresses.Len() > 0 && server.ID() != 0 && apiwrite.ServerIP(server) != "host.docker.internal" {
		if err := save(c, settings, addresses.Map); err != nil {
			return nil, err
		}
	}
	if newProxy {
		if err := servers.ChangeProxy(c.Unit, server, settings, proxyType); err != nil {
			return nil, err
		}
	}
	if validate {
		startValidation(c, server)
	}
	if err := c.Audit("api.server.updated", apiwrite.M("team_id", team, "server_uuid", server.UUID(), "server_name", server.Get("name"),
		"changed_fields", slices.DeleteFunc(slices.Clone(updateFields), func(field string) bool { return !in.Has(field) }))); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", server.UUID()))
}

// transferredChanges refuses another host or credentials for a server that another instance manages, because
// "Enable management" would then connect to a different host.
func transferredChanges(in apiwrite.Input, server *apiwrite.Record, keyUUID string) *apiwrite.Errors {
	errs := apiwrite.NewErrors()
	for _, field := range []struct {
		name    string
		changed bool
	}{
		{"ip", remote.NormalizeIP(in.Text("ip")) != remote.NormalizeIP(apiwrite.String(server.Raw("ip")))},
		{"user", in.Text("user") != apiwrite.ServerUser(server)},
		{"port", apiwrite.Int(in.Get("port")) != apiwrite.ServerPort(server)},
		{"private_key_uuid", in.Text("private_key_uuid") != keyUUID},
	} {
		if in.Filled(field.name) && field.changed {
			errs.Add(field.name, "This field cannot be changed on a transferred server.")
		}
	}
	return errs
}

func roleConflict(in apiwrite.Input) error {
	if !in.Filled("is_build_server") || !in.Filled("server_role") || in.Boolean("is_build_server", false) == (in.Text("server_role") == "build") {
		return nil
	}
	return apiwrite.InvalidField("is_build_server", "is_build_server is deprecated and conflicts with server_role. Send only server_role.")
}

// hostKeyOf is the normalized ssh_host_key of the request, or an error in errs.
func hostKeyOf(in apiwrite.Input, errs *apiwrite.Errors) string {
	text, _ := in.Get("ssh_host_key").(string)
	key := remote.NormalizeHostKeys(text)
	if in.Filled("ssh_host_key") && key == "" && !errs.Has("ssh_host_key") {
		errs.Add("ssh_host_key", invalidHostKey)
	}
	return key
}

func setHostKey(c *apiwrite.Call, settings *apiwrite.Record, key string) error {
	return save(c, settings, apiwrite.M("ssh_host_key", key, "ssh_host_key_source", "manual", "ssh_host_key_trusted_at", c.Now()))
}

func privateKey(c *apiwrite.Call, uuid string) (*apiwrite.Record, error) {
	key, err := c.Load("private_key", "team_id=$1 AND uuid=$2", c.P.TeamID, uuid)
	if err == nil && key == nil {
		err = apiwrite.NotFound("Private key")
	}
	return key, err
}

// keyUUID is $server->privateKey?->uuid.
func keyUUID(c *apiwrite.Call, server *apiwrite.Record) (string, error) {
	keys, err := c.List("private_key", "id", "id=$1", server.Raw("private_key_id"))
	if err != nil || len(keys) == 0 {
		return "", err
	}
	return keys[0].UUID(), nil
}

func endpointFree(c *apiwrite.Call, ip string, port int64, except *int64) error {
	used, err := servers.EndpointInUse(c.Unit, ip, port, except)
	if err == nil && used {
		err = apiwrite.FailMessage(400, "A server with this IP/Domain and SSH port is already in use.")
	}
	return err
}

// needsDeploy is deployAbilityForbiddenResponse().
func needsDeploy(c *apiwrite.Call, reason string) error {
	if c.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. "+reason)
}

func save(c *apiwrite.Call, rec *apiwrite.Record, changes *apiwrite.Map) error {
	if err := rec.Fill(changes); err != nil {
		return err
	}
	return c.Save(rec)
}

// updateSettings is $server->settings()->update([...]): one query without casts and model events.
func updateSettings(c *apiwrite.Call, server *apiwrite.Record, changes *apiwrite.Map) error {
	return servers.UpdateSettingsQuietly(c.Unit, server.ID(), changes)
}

func startValidation(c *apiwrite.Call, server *apiwrite.Record) {
	c.Dispatch(handoff.Job{Class: `App\Actions\Server\ValidateServer`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
}

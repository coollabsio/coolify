package servers

import (
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/models"
)

var updateFields = strings.Fields(`name description ip port user private_key_uuid validate_private_key server_role is_build_server instant_validate proxy_type
 concurrent_builds dynamic_timeout deployment_queue_limit server_disk_usage_notification_threshold server_disk_usage_check_frequency
 server_disk_usage_notification_interval_hours connection_timeout is_terminal_enabled wildcard_domain public_ipv4 public_ipv6 server_timezone
 backup_compression_cpu_percentage`)

var advancedFields = strings.Fields(`concurrent_builds dynamic_timeout deployment_queue_limit server_disk_usage_notification_threshold
 server_disk_usage_check_frequency server_disk_usage_notification_interval_hours connection_timeout server_timezone backup_compression_cpu_percentage`)

const keyCheckLimit = 5 * time.Minute

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(messages(), append(connectionRules("nullable"),
		apiwrite.F("validate_private_key", "boolean"),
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
	currentKey, err := keyUUID(c, server.Raw("private_key_id"))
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
	testKey := newKey && in.Boolean("validate_private_key", true)
	if validate || testKey {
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
	changes, newKeyID := in.Only("name", "description", "ip", "port", "user"), int64(0)
	if in.Filled("private_key_uuid") {
		key, err := privateKey(c, in.Text("private_key_uuid"))
		if err != nil {
			return nil, err
		}
		changes.Set("private_key_id", key.ID)
		newKeyID = key.ID
		c.KeepServerKey(server)
	}
	if in.Has("server_disk_usage_check_frequency") && !apiwrite.ValidateCron(in.Text("server_disk_usage_check_frequency")) {
		return nil, apiwrite.InvalidField("server_disk_usage_check_frequency", "Invalid Cron / Human expression for Disk Usage Check Frequency.")
	}
	if err := roleConflict(in); err != nil {
		return nil, err
	}
	settings, err := models.SettingsOf(c.Ctx, server.ID())
	if err != nil {
		return nil, err
	}
	isBuild := settings.EffectiveRole() == "build"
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
		runners, err := models.Exists[models.GithubRunnerConfig](c.Ctx, "server_id=$1 AND is_enabled", server.ID())
		if err != nil {
			return nil, err
		}
		if runners {
			return nil, apiwrite.InvalidField("server_role", "Disable the GitHub runners before you set this server to deployments only.")
		}
	}
	newProxy := apiwrite.Bool(proxyType) && !strings.EqualFold(proxyType, apiwrite.String(apiwrite.ServerProxy(server).Get("type")))
	if newProxy {
		if err := needsDeploy(c, "Changing the proxy type starts the new proxy on the server, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}
	var probedKey string
	if testKey {
		probedKey, err = checkKey(c, server.ID(), newKeyID, in.Text("user"), ip, int(port), moved)
		if err != nil {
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
	if err := models.Refresh(c.Ctx, settings); err != nil {
		return nil, err
	}
	if probedKey != "" {
		source := "tofu"
		if settings.IsUsable {
			source = "upgrade"
		}
		if err := models.Update(c.Ctx, settings, apiwrite.M("ssh_host_key", probedKey, "ssh_host_key_source", source, "ssh_host_key_trusted_at", c.Now())); err != nil {
			return nil, err
		}
	}
	if role != "" {
		// Through the model: its events turn Sentinel off on a build server.
		if err := models.Update(c.Ctx, settings, apiwrite.M("server_role", role, "is_build_server", role == "build")); err != nil {
			return nil, err
		}
	}
	if in.Has("is_terminal_enabled") {
		if err := updateSettings(c, server.ID(), apiwrite.M("is_terminal_enabled", in.Boolean("is_terminal_enabled", false))); err != nil {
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
		if err := updateSettings(c, server.ID(), values); err != nil {
			return nil, err
		}
	}
	if in.Has("wildcard_domain") {
		if err := updateSettings(c, server.ID(), apiwrite.M("wildcard_domain", in.Get("wildcard_domain"))); err != nil {
			return nil, err
		}
	}
	if addresses := in.Only("public_ipv4", "public_ipv6"); addresses.Len() > 0 && server.ID() != 0 && apiwrite.ServerIP(server) != "host.docker.internal" {
		if err := models.Update(c.Ctx, settings, addresses.Map); err != nil {
			return nil, err
		}
	}
	if newProxy {
		current, err := models.Of[models.Server](server)
		if err != nil {
			return nil, err
		}
		if err := servers.ChangeProxy(c.Unit, current, settings, proxyType); err != nil {
			return nil, err
		}
	}
	if validate {
		startValidation(c, server.ID())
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
		if in.Has(field.name) && field.changed && (field.name != "private_key_uuid" || in.Filled(field.name)) {
			errs.Add(field.name, "This field cannot be changed on a transferred server.")
		}
	}
	return errs
}

// checkKey refuses a private key that cannot connect, so the server keeps its key. It commits the unit.
func checkKey(c *apiwrite.Call, server, key int64, user, ip string, port int, moved bool) (string, error) {
	var probedKey string
	acting := c.Acting()
	cache, ok := acting.Remote.Cache.(remote.RedisCache)
	if !ok {
		return "", errors.New("servers: no Redis cache")
	}
	env := &serverstate.Env{DB: c.Effects.Writer, Cache: cache, Remote: acting.Remote, Queue: acting.Queue, Write: acting, Now: c.Now, Cloud: c.Cloud}
	c.SlowReply(keyCheckLimit)
	if err := c.Commit(); err != nil {
		return "", err
	}
	state, err := serverstate.Load(c.Ctx, c.Tx, server)
	if err != nil {
		return "", err
	}
	var problem string
	if moved {
		// CheckNewKey retries the old key at the same endpoint. Only retry it at the saved address.
		probe := *state
		target := *state.Server
		probe.Server = &target
		target.ProbeAddress(ip, port)
		target.PrivateKeyID.Int64, target.PrivateKeyID.Valid = key, true
		if user != "" {
			target.User = user
		}
		problem, err = env.ValidateConnection(c.Ctx, &probe)
		probedKey = target.Settings.HostKey.String
		if err == nil && problem != "" {
			state.Settings.Reachable = target.Settings.Reachable
			_, err = env.ValidateConnection(c.Ctx, state)
		}
	} else {
		problem, err = env.CheckNewKey(c.Ctx, state, key, user)
	}
	if err == nil && problem != "" {
		err = apiwrite.InvalidField("private_key_uuid", "Server is not reachable. Check this documentation for further help. Error: "+problem)
	}
	return probedKey, err
}

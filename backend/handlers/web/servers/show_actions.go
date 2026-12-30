package servers

import (
	"errors"
	"log"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/jobs/cloud"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serversetup"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

const (
	notFetched   = "Could not collect server details. Check the application logs for the remote command output."
	managedAway  = "This server is managed by another Coolify instance."
	reachableNow = "Server is reachable."
)

// ownAction finds the server in the teams of the user and checks that the user may update it.
func ownAction(fn func(*webauth.Context, *Server) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := FindOwn(c, c.Params["server_uuid"])
		if err != nil {
			return nil, err
		}
		if err := s.Authorize(c); err != nil {
			return nil, err
		}
		return fn(c, s)
	}
}

// errorToast is the toast of an exception that PHP catches.
func errorToast(err error) (toast, error) {
	text, ok := webaction.Escaped(err)
	if !ok {
		return toast{}, err
	}
	return toast{kind: "error", html: text}, nil
}

// toastFailure answers with the toast of an exception, after props.
func toastFailure(c *webauth.Context, err error, props inertia.Props) (*webauth.Response, error) {
	shown, err := errorToast(err)
	if err != nil {
		return nil, err
	}
	return toasts(c, props, shown)
}

func unreachableToast(problem string) toast {
	return toast{"error", "Server is not reachable.", `Please validate your configuration and connection.<br><br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br>Error: ` + phpvalue.EscapeHTML(problem)}
}

// rejected is ServerSettingsRejected: reset has the values that the form shows again.
type rejected struct {
	webauth.Refusal
	reset inertia.Props
}

func (r rejected) Unwrap() error { return r.Refusal }

func generalRules(description any, saved any) []apiwrite.FieldRules {
	described := apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)
	if description == saved {
		// Older descriptions can contain characters that the current rules reject.
		described = apiwrite.F("description", "nullable")
	}
	return []apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), described,
		apiwrite.F("ip", "required", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("user", apiwrite.RulesOf("serverUsernameRules()")...),
		apiwrite.F("port", "required|integer|between:1,65535"), apiwrite.F("connectionTimeout", "required|integer|min:1|max:300"),
		apiwrite.F("wildcardDomain", "nullable|url"), apiwrite.F("publicIpv4", "nullable|ipv4"), apiwrite.F("publicIpv6", "nullable|ipv6"),
		apiwrite.F("serverTimezone", "required"),
	}
}

var generalMessages = sync.OnceValue(func() apiwrite.Messages {
	all := apiwrite.Messages{}
	maps.Copy(all, apiwrite.MessagesOf("combinedMessages()"))
	all["ip.required"] = "The IP Address field is required."
	all["user.required"] = "The User field is required."
	maps.Copy(all, apiwrite.MessagesOf("serverUsernameMessages()"))
	maps.Copy(all, apiwrite.Messages{
		"port.required":              "The Port field is required.",
		"connectionTimeout.required": "The SSH Connection Timeout field is required.",
		"connectionTimeout.integer":  "The SSH Connection Timeout must be an integer.",
		"connectionTimeout.min":      "The SSH Connection Timeout must be at least 1 second.",
		"connectionTimeout.max":      "The SSH Connection Timeout must not exceed 300 seconds.",
		"wildcardDomain.url":         "The Wildcard Domain must be a valid URL.",
		"publicIpv4.ipv4":            "The Public IPv4 must be a valid IPv4 address.",
		"publicIpv6.ipv6":            "The Public IPv6 must be a valid IPv6 address.",
		"serverTimezone.required":    "The Server Timezone field is required.",
	})
	return all
})

// saveGeneral is UpdateServerGeneralSettings with the change of ChangeServerRole: an empty role keeps the role.
func (s *Server) saveGeneral(c *webauth.Context, in apiwrite.Input, role string) error {
	return s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		var description any
		if server.Description != nil {
			description = *server.Description
		}
		if err := webaction.Validate(in, generalMessages(), generalRules(in.Get("description"), description)...); err != nil {
			return err
		}
		ip, user, port := remote.NormalizeIP(in.Text("ip")), in.Text("user"), apiwrite.Int(in.Get("port"))
		savedUser, err := models.Get(u.Ctx, server, "user")
		if err != nil {
			return err
		}
		moved := ip != remote.NormalizeIP(server.IP) || port != server.Port
		if s.IsTransferredAway() && (moved || user != savedUser) {
			return rejected{"The IP address, SSH user, and SSH port of a transferred server cannot be changed.", inertia.P("ip", s.IP, "user", s.User, "port", server.Port)}
		}
		if moved {
			id := s.ID
			used, err := servers.EndpointInUse(u, ip, port, &id)
			if err != nil {
				return err
			}
			if used {
				return rejected{"A server with this IP/Domain and SSH port already exists.", inertia.P("ip", s.IP, "port", server.Port)}
			}
		}
		if err := models.Update(u.Ctx, server, apiwrite.M("name", in.Get("name"), "description", in.Get("description"), "ip", ip, "user", user, "port", port)); err != nil {
			return err
		}
		// The events of the server can write to the settings row.
		if err := models.Refresh(u.Ctx, settings); err != nil {
			return err
		}
		if !slices.Contains(apiwrite.Timezones(), in.Text("serverTimezone")) {
			// PHP saved the server before this check.
			return webauth.Keep(rejected{"Invalid timezone.", inertia.P("serverTimezone", "UTC", "ip", ip)})
		}
		values := apiwrite.M()
		if role != "" {
			values.Set("server_role", role)
			values.Set("is_build_server", role == "build")
		}
		values.Set("connection_timeout", in.Get("connectionTimeout"))
		values.Set("wildcard_domain", in.Get("wildcardDomain"))
		if !s.IsLocalhost() {
			values.Set("public_ipv4", in.Get("publicIpv4"))
			values.Set("public_ipv6", in.Get("publicIpv6"))
		}
		values.Set("server_timezone", in.Get("serverTimezone"))
		return SaveSettings(u, server, settings, "ui.server.settings_updated", values)
	})
}

// generalInput is the `form` value of the request.
func generalInput(c *webauth.Context) apiwrite.Input {
	form, _ := c.Form().Get("form").(*apiwrite.Map)
	out := apiwrite.M()
	for _, field := range []string{"name", "description", "ip", "user", "port", "connectionTimeout", "wildcardDomain", "publicIpv4", "publicIpv6", "serverTimezone"} {
		var value any
		if form != nil {
			value = form.Get(field)
		}
		out.Set(field, value)
	}
	return apiwrite.Input{Map: out}
}

// saveForm is ServerShowController::saveForm(). It gives the props of the answer without the toasts.
func (s *Server) saveForm(c *webauth.Context, role string) (props inertia.Props, shown []toast, saved bool, err error) {
	if err := s.saveGeneral(c, generalInput(c), role); err != nil {
		reset := inertia.P()
		var r rejected
		if errors.As(err, &r) {
			reset = r.reset
		}
		failure, err := errorToast(err)
		return inertia.P("saved", false, "reset", reset), []toast{failure}, false, err
	}
	fresh, err := s.reload(c)
	if err != nil {
		return nil, nil, false, err
	}
	*s = *fresh
	return inertia.P("saved", true, "form", s.generalForm()), nil, true, nil
}

// ShowSave is ServerShowController::save().
var ShowSave = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) { return s.answerSaved(c, "", nil) })

func (s *Server) answerSaved(c *webauth.Context, role string, before []toast) (*webauth.Response, error) {
	props, shown, saved, err := s.saveForm(c, role)
	if err != nil {
		return nil, err
	}
	if saved {
		shown = []toast{{kind: "success", html: "Server settings updated."}}
	}
	return toasts(c, props, append(before, shown...)...)
}

// ShowRole is ServerShowController::role().
var ShowRole = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	in := c.Form()
	role, _ := in.Get("role").(string)
	if !slices.Contains([]string{"deployment", "build", "both"}, role) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", "The selected server role is invalid."))
	}
	// A confirmation answers only the question about "both".
	if problem, err := s.roleProblem(c, role); err != nil {
		return nil, err
	} else if problem != "" {
		return c.JSON(http.StatusOK, inertia.P("toasts", toastRows([]toast{{kind: "error", html: phpvalue.EscapeHTML(problem)}}), "saved", false))
	}
	if role == "both" && s.Role != "both" && !in.Boolean("confirmed", false) {
		return toasts(c, inertia.P("confirm", true))
	}
	var before []toast
	if role == "build" && !s.BuildSentinel && (s.Is("is_metrics_enabled") || s.Is("is_sentinel_enabled")) {
		before = []toast{{kind: "info", html: "Sentinel has been turned off. To keep metrics on this build server, turn on Sentinel on the Sentinel page."}}
	}
	return s.answerSaved(c, role, before)
})

// roleProblem is ChangeServerRole::check(): the reason why the server cannot get the role.
func (s *Server) roleProblem(c *webauth.Context, role string) (problem string, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		switch role {
		case "deployment":
			enabled, err := models.Exists[models.GithubRunnerConfig](u.Ctx, "server_id=$1 AND is_enabled", s.ID)
			if enabled {
				problem = "Disable the GitHub runners before you set this server to deployments only."
			}
			return err
		case "build":
			empty, err := servers.IsEmpty(u, s.ID, nil)
			if !empty {
				problem = "Move or remove the existing resources before you set this server to build only."
			}
			return err
		}
		return nil
	})
	return problem, err
}

// refreshProvider asks the provider p for the state of the server, and reads the server again.
func (s *Server) refreshProvider(c *webauth.Context, p *cloudProvider) (status string, err error) {
	value, err := cloud.RefreshState(c, dependencies(c), s.Server)
	if err != nil {
		return "", err
	}
	if value == nil && p.key != "vultr" {
		value = s.Row.Get(p.statusColumn)
	}
	fresh, err := s.reload(c)
	if err != nil {
		return "", err
	}
	*s = *fresh
	return apiwrite.String(value), nil
}

const vultrGone = "Vultr instance is deleted or no longer accessible. Relink this server before validating."

// ShowValidate is ServerShowController::startValidation().
var ShowValidate = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	stop := inertia.P("start", false)
	if c.Form().Boolean("restorePreviousIp", false) {
		var restoredIP string
		err := c.Write(func(u *apiwrite.Unit) error {
			row, err := models.LoadOwnedRecord[models.Server](u, s.TeamID, "id=$2", s.ID)
			if err != nil {
				return err
			}
			if row == nil {
				return webauth.Missing("Server")
			}
			_, err = servers.RestorePreviousIP(u, row, false)
			restoredIP = apiwrite.ServerIP(row)
			return err
		})
		if err != nil {
			return toastFailure(c, err, stop)
		}
		return toasts(c, inertia.P("start", true, "restoredIp", restoredIP))
	}
	if s.IsTransferredAway() {
		return toasts(c, stop, toast{"error", "Cannot revalidate", "This server was transferred to another Coolify instance. Manage it from the target instance instead."})
	}
	if vultr := providerByKey("vultr"); apiwrite.Bool(s.Row.Get(vultr.column)) {
		status, err := s.refreshProvider(c, vultr)
		if err != nil {
			return toastFailure(c, err, stop)
		}
		if slices.Contains([]string{"stopped", "suspended", "deleted"}, status) {
			message := vultrGone
			if status != "deleted" {
				message = "Vultr instance is " + status + ". Power it on before validating."
			}
			return toasts(c, stop, toast{kind: "error", html: message})
		}
	}
	if s.Row.Get("validation_logs") != nil {
		if err := s.saveValidation(c, nil); err != nil {
			return nil, err
		}
	}
	return toasts(c, inertia.P("start", true))
})

// ShowCheckLocalhost is ServerShowController::checkLocalhost().
var ShowCheckLocalhost = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	props, shown, saved, err := s.saveForm(c, "")
	if err != nil {
		return nil, err
	}
	if !saved {
		// PHP decodes the answer of save() to an array first, so an empty object becomes a list.
		if reset, _ := props.Get("reset").(inertia.Props); len(reset) == 0 {
			props = props.With("reset", []any{})
		}
		return toasts(c, props, shown...)
	}
	if err := s.throttleValidation(c); err != nil {
		return toastFailure(c, err, props)
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	problem, err := env.ValidateConnection(c, s.Server)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return toasts(c, props, unreachableToast(problem))
	}
	if err := env.UpdateSettings(c, s.Server, apiwrite.M("is_reachable", true, "is_usable", true)); err != nil {
		return nil, err
	}
	if err := env.ReachabilityChanged(c, s.ID); err != nil {
		return nil, err
	}
	s.saveDetails(c, serversetup.Setup{Env: env, Server: s.Server})
	return toasts(c, props, toast{kind: "success", html: reachableNow})
})

// saveDetails is gatherServerMetadata(): a failure is only logged.
func (s *Server) saveDetails(c *webauth.Context, setup serversetup.Setup) (saved bool) {
	start, before := setup.Env.Now().Truncate(time.Second), s.Metadata
	if err := setup.SaveMetadata(c); err != nil {
		log.Printf("cannot read the details of server %d: %v", s.ID, err)
		return false
	}
	fresh, err := s.reload(c)
	if err != nil || fresh.Metadata == nil {
		return false
	}
	*s = *fresh
	collected, err := time.Parse("2006-01-02T15:04:05-07:00", apiwrite.String(s.Metadata.Get("collected_at")))
	if err != nil || collected.Before(start) {
		return false
	}
	if reflect.DeepEqual(s.Metadata, before) {
		return true
	}
	if err := s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		return u.Audit("ui.server.updated", AuditContext(server, "changed_fields", []string{"server_metadata"}))
	}); err != nil {
		log.Printf("cannot write the audit event of server %d: %v", s.ID, err)
	}
	return true
}

// ShowMetadata is ServerShowController::refreshMetadata().
var ShowMetadata = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	token, err := s.hasCloudToken(c)
	if err != nil {
		return nil, err
	}
	var shown []toast
	refreshed := token && !s.IsTransferredAway() && s.linkedProvider() != nil
	if refreshed {
		if shown, err = s.refreshStatus(c, false); err != nil {
			return toastFailure(c, err, nil)
		}
	}
	if !s.Functional() {
		last := toast{kind: "error", html: "Validate the server connection before fetching details."}
		if refreshed {
			last = toast{kind: "info", html: "Provider status refreshed. Validate the server connection to fetch server details."}
		}
		return toasts(c, nil, append(shown, last)...)
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	last := toast{kind: "error", html: notFetched}
	if s.saveDetails(c, serversetup.Setup{Env: env, Server: s.Server}) {
		last = toast{kind: "success", html: "Server details refreshed."}
	}
	return toasts(c, nil, append(shown, last)...)
})

func capitalized(status string) string {
	if status == "" {
		status = "unknown"
	}
	return phpvalue.EscapeHTML(phpvalue.UCFirst(status))
}

// refreshStatus is RefreshServerProviderStatus::handle().
func (s *Server) refreshStatus(c *webauth.Context, manual bool) ([]toast, error) {
	if s.IsTransferredAway() {
		return nil, nil
	}
	token, err := s.hasCloudToken(c)
	if err != nil {
		return nil, err
	}
	p := s.linkedProvider()
	if p == nil || !token {
		if p == nil {
			p = providerByKey("hetzner")
		}
		return []toast{{kind: "error", html: "This server is not associated with " + p.notLinked + " or token."}}, nil
	}
	status, err := s.refreshProvider(c, p)
	if err != nil {
		return nil, err
	}
	var shown []toast
	if manual {
		shown = []toast{{kind: "success", html: p.thing + " status refreshed: " + capitalized(status)}}
	}
	// A server that is off at Hetzner can still be reachable for Coolify.
	if p.key != "hetzner" || status != "off" || !s.Server.Settings.Reachable {
		return shown, nil
	}
	if err := s.throttleValidation(c); err != nil {
		return nil, err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	problem, err := env.ValidateConnection(c, s.Server)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return append(shown, unreachableToast(problem)), nil
	}
	if err := env.UpdateSettings(c, s.Server, apiwrite.M("is_reachable", true, "is_usable", true)); err != nil {
		return nil, err
	}
	return append(shown, toast{kind: "success", html: reachableNow}), env.ReachabilityChanged(c, s.ID)
}

// ShowProviderStatus is ServerShowController::providerStatus(). Every member of the team can see the server.
func ShowProviderStatus(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	shown, err := s.refreshStatus(c, c.Form().Boolean("manual", false))
	if err != nil {
		return toastFailure(c, err, nil)
	}
	return toasts(c, nil, shown...)
}

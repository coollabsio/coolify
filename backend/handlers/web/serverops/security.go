package serverops

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"time"

	webservers "app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/privatekeys"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serversetup"
	"app/internal/sshkeys"
	"app/internal/webaction"
	"app/internal/webauth"
)

const hostKeySaved = "The host key settings were saved. Coolify now checks the connection again."

// toastOf is the value of the toast prop in a JSON answer. html is HTML.
func toastOf(kind, html string) inertia.Props {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	return inertia.P("type", kind, "title", title, "description", html)
}

// SecurityPage is ServerSecurityController::show().
func SecurityPage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	quantum, err := postQuantum(c, s)
	if err != nil {
		return nil, err
	}
	path := func(route string) string { return serverPath(c, s, "server.security."+route) }
	return webservers.Render(c, s, "server.security", "Server/Security", inertia.P("title", titled(s, "Security"),
		"hostKey", hostKey(c, s), "terminalEnabled", s.Is("is_terminal_enabled"), "postQuantum", quantum,
		"urls", inertia.P("hostKey", path("host-key.change"), "terminal", path("terminal.toggle"), "connection", path("connection"),
			"postQuantumCheck", path("post-quantum.check"), "patches", path("patches"))))
}

// MovedPage opens the new page of an old address, which links in sent notifications still use.
func MovedPage(route, fragment string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return c.Redirect(c.Path(route, "server_uuid", c.Params["server_uuid"]) + fragment), nil
	}
}

// hostKey is ServerSecurityController::hostKey().
func hostKey(c *webauth.Context, s *webservers.Server) inertia.Props {
	mode, instance := c.App.Write.Remote.HostKeyMode(s.Server.Server), remote.ConfigFromEnv().HostKeyChecking
	pinned, pending := apiwrite.HostKeyFingerprints(s.Setting("ssh_host_key")), s.Setting("ssh_host_key_pending")
	var hash any
	if apiwrite.Bool(pending) {
		hash = sha256Hex(pending)
	}
	check := "warn"
	if s.Is("is_ssh_host_key_check_enforced") {
		check = "enforce"
	}
	details := "Saved on the next connection · "
	if len(pinned) > 0 {
		source, known := map[string]string{"tofu": "Saved on the first connection", "upgrade": "Saved on the first connection after the Coolify upgrade",
			"transfer": "Moved with the server transfer", "manual": "Saved by a user"}[s.Setting("ssh_host_key_source")]
		if !known {
			source = "Saved"
		}
		if trusted := s.Settings.Get("ssh_host_key_trusted_at"); trusted != nil {
			source += " · Trusted " + webservers.Time(trusted).UTC().Format(time.DateTime) + " UTC"
		}
		details = source + " · "
	}
	label := "Mode: " + mode
	if mode == "enforce" && instance != "enforce" {
		label += " (set for this server)"
	}
	disabled := s.Is("is_ssh_host_key_check_disabled")
	return inertia.P("mode", mode, "instanceMode", instance, "fingerprints", pinned, "pendingFingerprints", apiwrite.HostKeyFingerprints(pending),
		"pendingKeyHash", hash, "checkDisabled", disabled, "checkMode", check, "showModeChoice", instance != "enforce" && instance != "off" && !disabled,
		"details", details, "modeLabel", label)
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

var quantumName = regexp.MustCompile(`(?i)ml-?kem|ml-?dsa|slh-?dsa|sntrup`)

// quantumBadge is PostQuantum::badge() for the types key-exchange and key.
func quantumBadge(name any, kind string) any {
	text := apiwrite.String(name)
	switch {
	case apiwrite.Blank(text):
		return nil
	case quantumName.MatchString(text):
		return inertia.P("label", "Post quantum", "type", "success")
	case kind == "key-exchange":
		return inertia.P("label", "Classical", "type", "warning")
	}
	return inertia.P("label", "Classical", "type", "neutral")
}

func algorithm(name any, kind string) inertia.Props {
	return inertia.P("name", name, "badge", quantumBadge(name, kind))
}

// firstWord is strtok($text, ' ') ?: null.
func firstWord(text string) any {
	word, _, _ := strings.Cut(strings.TrimLeft(text, " "), " ")
	if !apiwrite.Bool(word) {
		return nil
	}
	return word
}

var openSSH = regexp.MustCompile(`^OpenSSH_(\d+\.\d+)`)

// postQuantum is ServerSecurityController::postQuantum().
func postQuantum(c *webauth.Context, s *webservers.Server) (inertia.Props, error) {
	software, exchange := s.Metadata.Get("ssh_server_software"), s.Metadata.Get("ssh_key_exchange")
	var isQuantum any
	if name := apiwrite.String(exchange); !apiwrite.Blank(name) {
		isQuantum = quantumName.MatchString(name)
	}
	var shown, rotate any
	if s.PrivateKeyID.Valid {
		var key *apiwrite.Record
		if err := c.App.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
			key, err = u.Load("private_key", "id=$1", s.PrivateKeyID.Int64)
			return err
		}); err != nil {
			return nil, err
		}
		if key != nil {
			public := sshkeys.PublicKey(key.Text("private_key"))
			ready := strings.HasPrefix(public, "ssh-mldsa44-ed25519 ")
			shown = append(algorithm(firstWord(public), "key"), inertia.P("label", key.Get("name"), "url", serverPath(c, s, "server.private-key"), "isPostQuantum", ready)...)
			version := openSSH.FindStringSubmatch(apiwrite.String(software))
			if !ready && version != nil && phpvalue.CompareVersions(version[1], "10.6") >= 0 && canChangeKey(c, key) {
				rotation, err := privatekeys.Rotation(c, key)
				if err != nil {
					return nil, err
				}
				rotate = inertia.P("rotation", rotation, "urls", inertia.P("rotate", c.Path("security.private-key.rotate", "key_uuid", key.UUID()),
					"editor", c.Path("security.private-key.editor", "key_uuid", key.UUID())))
			}
		}
	}
	return inertia.P("software", software, "keyExchange", algorithm(exchange, "key-exchange"),
		"hostKey", algorithm(firstWord(s.Setting("ssh_host_key")), "key"), "privateKey", shown, "isPostQuantumKeyExchange", isQuantum, "rotate", rotate), nil
}

// canChangeKey is PrivateKeyPolicy::update().
func canChangeKey(c *webauth.Context, key *apiwrite.Record) bool {
	return key.Raw("team_id") != nil && adminOf(c, apiwrite.Int(key.Raw("team_id")))
}

// confirmPassword checks the password of a dialog. PHP hides a rate limit behind the text for a wrong password.
func confirmPassword(c *webauth.Context) error {
	message, _, err := c.AskPassword(c.Input["password"], true)
	if err == nil && message != "" {
		return webauth.Fail("password", "The provided password is incorrect.")
	}
	return err
}

// throttleValidation is Server::throttleValidation().
func throttleValidation(u *apiwrite.Unit, s *webservers.Server) error {
	refused, err := servers.ThrottleValidation(u, s.TeamID, s.IP)
	if err != nil || refused == nil {
		return err
	}
	body, _ := refused.Body.(*apiwrite.Map)
	return refusal(apiwrite.String(body.Get("message")))
}

// ChangeHostKey is ServerSecurityController::changeHostKey().
func ChangeHostKey(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil,
		apiwrite.F("change", "required", "in:trust,reset,disable,mode"),
		apiwrite.F("pendingKeyHash", "required_if:change,trust", "nullable", "string", "max:128"),
		apiwrite.F("disabled", "required_if:change,disable", "boolean"),
		apiwrite.F("mode", "required_if:change,mode", "nullable", "in:warn,enforce"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	refused := func(err error) (*webauth.Response, error) {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		return c.JSON(http.StatusOK, inertia.P("changed", false, "toast", toastOf("error", escape(text))))
	}
	if s.IsTransferredAway() {
		return refused(refusal("This server was transferred to another Coolify instance."))
	}
	change := in.Text("change")
	if change != "mode" {
		if err := confirmPassword(c); err != nil {
			return nil, err
		}
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		return setHostKeyTrust(u, s, server, settings, change, in)
	})
	if err != nil {
		return refused(err)
	}
	return c.JSON(http.StatusOK, inertia.P("changed", true, "toast", toastOf("success", hostKeySaved)))
}

// setHostKeyTrust is ChangeServerHostKey::handle().
func setHostKeyTrust(u *apiwrite.Unit, s *webservers.Server, server, settings *apiwrite.Record, change string, in apiwrite.Input) error {
	if err := throttleValidation(u, s); err != nil {
		return err
	}
	previous := apiwrite.HostKeyFingerprints(settings.Text("ssh_host_key"))
	var action string
	var columns *apiwrite.Map
	switch change {
	case "trust":
		pending := settings.Text("ssh_host_key_pending")
		if apiwrite.Blank(pending) {
			return refusal("There is no new host key to trust.")
		}
		if subtle.ConstantTimeCompare([]byte(sha256Hex(pending)), []byte(in.Text("pendingKeyHash"))) != 1 {
			return refusal("The server sent another new host key. Reload the page and compare the key again.")
		}
		action, columns = "trusted", apiwrite.M("ssh_host_key", pending, "ssh_host_key_source", "manual", "ssh_host_key_trusted_at", u.Now(), "ssh_host_key_pending", nil)
	case "reset":
		action, columns = "reset", apiwrite.M("ssh_host_key", nil, "ssh_host_key_source", nil, "ssh_host_key_trusted_at", nil, "ssh_host_key_pending", nil)
	case "disable":
		if disabled := in.Boolean("disabled", false); disabled {
			action, columns = "check_disabled", apiwrite.M("is_ssh_host_key_check_disabled", true, "is_ssh_host_key_check_enforced", false)
		} else {
			action, columns = "check_enabled", apiwrite.M("is_ssh_host_key_check_disabled", false)
		}
	case "mode":
		if apiwrite.Bool(settings.Get("is_ssh_host_key_check_disabled")) {
			return refusal("The host key check is disabled for this server. Reload the page and enable the check first.")
		}
		enforce := in.Text("mode") == "enforce"
		if action = "check_not_enforced"; enforce {
			action = "check_enforced"
		}
		columns = apiwrite.M("is_ssh_host_key_check_enforced", enforce)
	}
	for _, name := range columns.Keys() {
		if err := settings.Set(name, columns.Get(name)); err != nil {
			return err
		}
	}
	if err := u.Save(settings); err != nil {
		return err
	}
	if err := u.Audit("ui.server.ssh_host_key."+action, webservers.AuditContext(server, "previous_fingerprints", previous,
		"fingerprints", apiwrite.HostKeyFingerprints(settings.Text("ssh_host_key")))); err != nil {
		return err
	}
	u.StopMaster(server.ID())
	u.Dispatch(handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	return nil
}

// ToggleTerminal is ServerSecurityController::toggleTerminal().
func ToggleTerminal(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if err := confirmPassword(c); err != nil {
		return nil, err
	}
	status := "disabled"
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		enabled := !apiwrite.Bool(settings.Get("is_terminal_enabled"))
		if enabled {
			status = "enabled"
		}
		if err := settings.Set("is_terminal_enabled", enabled); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		return u.Audit("ui.server.terminal_access."+status, webservers.AuditContext(server))
	})
	if err != nil {
		return dialogError(c, err)
	}
	return dialog(c, "success", "Terminal access has been "+status+".")
}

// SecurityConnection is ServerSecurityController::connection().
func SecurityConnection(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("functional", s.Functional()))
}

// CheckPostQuantum is ServerSecurityController::checkPostQuantum().
func CheckPostQuantum(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	var shown any
	if c.Form().Boolean("onlyWhenUnknown", false) {
		if !s.Metadata.Has("ssh_server_software") && s.Functional() {
			if _, err := gatherDetails(c, s); err != nil {
				return nil, err
			}
		}
	} else if err := c.Write(func(u *apiwrite.Unit) error { return throttleValidation(u, s) }); err != nil {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		shown = toastOf("error", escape(text))
	} else if found, err := gatherDetails(c, s); err != nil {
		return nil, err
	} else if found {
		shown = toastOf("success", "SSH checked.")
	} else {
		shown = toastOf("error", "Could not connect to the server.")
	}
	if s, err = webservers.Load(c, c.App.DB, s.ID); err != nil {
		return nil, err
	}
	quantum, err := postQuantum(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("postQuantum", quantum, "toast", shown))
}

// gatherDetails is $server->gatherServerMetadata(). found is false when the server gave no details.
func gatherDetails(c *webauth.Context, s *webservers.Server) (found bool, err error) {
	env, err := webaction.Environment(c)
	if err != nil {
		return false, err
	}
	start := env.Now().Truncate(time.Second)
	if err := (serversetup.Setup{Env: env, Server: s.Server}).SaveMetadata(c); err != nil {
		return false, err
	}
	fresh, err := webservers.Load(c, c.App.DB, s.ID)
	if err != nil {
		return false, err
	}
	collected, err := time.Parse("2006-01-02T15:04:05-07:00", apiwrite.String(fresh.Metadata.Get("collected_at")))
	if err != nil || collected.Before(start) {
		return false, nil
	}
	return true, s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		return u.Audit("ui.server.updated", webservers.AuditContext(server, "changed_fields", []string{"server_metadata"}))
	})
}

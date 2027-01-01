package settings

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/config"
	"app/internal/domainconnect"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

var (
	advancedSwitches = []string{"is_registration_enabled", "disable_registration_when_oauth_enabled", "do_not_track", "is_dns_validation_enabled", "is_api_enabled",
		"is_sponsorship_popup_enabled", "disable_two_step_confirmation", "is_passkey_enabled", "is_mcp_server_enabled", "webhook_allow_localhost", "is_terminal_api_enabled"}
	advancedTexts    = []string{"custom_dns_servers", "allowed_ips", "trusted_proxies", "webhook_allowed_internal_hosts", "domain_connect_private_key", "image_cdn_url"}
	advancedNumbers  = []string{"server_validation_rate_limit_seconds", "server_validation_max_failures_per_ip", "server_validation_max_failures_per_team"}
	advancedStorages = []string{"avatar_storage", "file_download_storage", "upload_storage"}
)

func dnsServersRule(_ *apiwrite.Validation, _ string, value any) []string {
	if invalid := invalidEntries(apiwrite.String(value), validDNSServer); invalid != nil {
		return []string{"The following entries are not valid DNS server IP addresses: " + strings.Join(invalid, ", ")}
	}
	return nil
}

func allowedIPsRule(_ *apiwrite.Validation, _ string, value any) []string {
	if invalid := invalidEntries(apiwrite.String(value), validSource); invalid != nil {
		return []string{"The following entries are not valid IP addresses or CIDR notations: " + strings.Join(invalid, ", ")}
	}
	return nil
}

func Advanced(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	return showAdvanced(c, nil, nil)
}

// advancedForm reads the submitted fields. The error is the text for the user when a field has the wrong type.
func advancedForm(c *webauth.Context) (*apiwrite.Map, error) {
	var rules []apiwrite.FieldRules
	for _, field := range advancedSwitches {
		rules = append(rules, apiwrite.F(field, "required|boolean"))
	}
	for _, field := range advancedTexts {
		rules = append(rules, apiwrite.F(field, "nullable|string"))
	}
	for _, field := range advancedStorages {
		rules = append(rules, apiwrite.F(field, "required|string"))
	}
	in := c.Form()
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Refusal(errs.First())
	}
	form := apiwrite.M()
	for _, field := range advancedSwitches {
		form.Set(field, in.Boolean(field, false))
	}
	for _, field := range slices.Concat(advancedTexts, advancedStorages) {
		form.Set(field, in.Get(field))
	}
	for _, field := range advancedNumbers {
		var value any
		switch in.Get(field).(type) {
		case nil, []any, *apiwrite.Map:
		default:
			value = in.Text(field)
		}
		form.Set(field, value)
	}
	return form, nil
}

// savedAdvanced is the form with the saved values. The Domain Connect key never goes to the browser.
func savedAdvanced(settings *apiwrite.Record) *apiwrite.Map {
	form := apiwrite.M()
	for _, field := range advancedSwitches {
		value := settings.Get(field)
		form.Set(field, apiwrite.Bool(value) || value == nil && field == "is_passkey_enabled")
	}
	for _, field := range []string{"custom_dns_servers", "allowed_ips", "trusted_proxies", "image_cdn_url"} {
		form.Set(field, settings.Get(field))
	}
	var hosts []string
	saved, _ := settings.Get("webhook_allowed_internal_hosts").([]any)
	for _, host := range saved {
		hosts = append(hosts, apiwrite.String(host))
	}
	form.Set("webhook_allowed_internal_hosts", strings.Join(hosts, ","))
	form.Set("domain_connect_private_key", nil)
	form.Set("avatar_storage", "local")
	if storage := apiwrite.String(settings.Get("avatar_s3_storage_id")); settings.Text("avatar_storage_type") == "s3" && phpvalue.Truthy(storage) {
		form.Set("avatar_storage", "s3:"+storage)
	}
	form.Set("file_download_storage", storageValue(settings, "file_download_s3_storage_id", "stream"))
	form.Set("upload_storage", storageValue(settings, "upload_s3_storage_id", "local"))
	for _, field := range advancedNumbers {
		form.Set(field, settings.Text(field))
	}
	return form
}

func storageValue(settings *apiwrite.Record, column, none string) string {
	if storage := settings.Text(column); phpvalue.Truthy(storage) {
		return "s3:" + storage
	}
	return none
}

// showAdvanced renders the page. A nil form shows the saved values.
func showAdvanced(c *webauth.Context, form *apiwrite.Map, fieldErrors inertia.Props) (*webauth.Response, error) {
	var theme, base string
	var connect any
	var nodes, flux inertia.Props
	options := []any{inertia.P("value", "local", "label", "Local storage")}
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if form == nil {
			form = savedAdvanced(settings)
		}
		instance, err := models.Of[models.InstanceSettings](settings)
		if err != nil {
			return err
		}
		theme, base = settings.Text("custom_theme"), notify.BaseURL(instance)
		if nodes, flux, err = AdvancedNodeProps(instance); err != nil {
			return err
		}
		if u.Cloud {
			connect = inertia.P("keyConfigured", phpvalue.Truthy(settings.Text("domain_connect_private_key")), "envKeyConfigured", phpvalue.Truthy(config.Get().Domains.PrivateKey))
		}
		storages, err := models.List[models.S3Storage](u.Ctx, "name", "type='s3' AND team_id=0 AND is_usable")
		for _, storage := range storages {
			options = append(options, inertia.P("value", "s3:"+strconv.FormatInt(storage.ID, 10), "label", storage.Name+" (S3)"))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	// The browser keeps a typed key until a save clears the field.
	shown := inertia.Props{}
	for _, field := range form.Keys() {
		if value := form.Get(field); field != "domain_connect_private_key" || value == nil {
			shown = shown.With(field, value)
		}
	}
	if fieldErrors == nil {
		fieldErrors = inertia.Props{}
	}
	admin := c.User.InstanceAdmin()
	var code any
	if normalized, ok := normalizeTheme(theme); ok {
		code = normalized
	}
	return c.Render("Settings/Advanced", inertia.P(
		"title", "Advanced Settings | Coolify", "form", shown, "fieldErrors", fieldErrors, "canUpdate", admin, "storageOptions", options,
		"isCloud", c.Cloud(), "isDev", c.App.Env == "local", "mcpUrl", c.URL("/mcp"), "baseUrl", strings.TrimRight(base, "/"),
		"apiTokensUrl", c.Path("security.api-tokens"), "domainConnect", connect, "nodes", nodes, "flux", flux,
		"customTheme", inertia.P("code", code, "canUpdate", admin, "url", c.Path("settings.advanced.custom-theme")),
		"urls", inertia.P("submit", c.Path("settings.advanced.submit"), "instantSave", c.Path("settings.advanced.instant-save"),
			"nodes", c.Path("settings.advanced.nodes"), "fluxUrl", c.Path("settings.advanced.flux-url"),
			"clearDomainConnectPrivateKey", c.Path("settings.advanced.domain-connect-key.clear")),
	))
}

func SaveAdvanced(c *webauth.Context) (*webauth.Response, error) { return changeAdvanced(c, true) }

func InstantSaveAdvanced(c *webauth.Context) (*webauth.Response, error) {
	return changeAdvanced(c, false)
}

var advancedRules = func() []apiwrite.FieldRules {
	rules := []apiwrite.FieldRules{
		apiwrite.F("custom_dns_servers", "nullable", "string", dnsServersRule),
		apiwrite.F("allowed_ips", "nullable", "string", allowedIPsRule),
		apiwrite.F("trusted_proxies", "nullable|string|max:2000"),
		apiwrite.F("image_cdn_url", "nullable|url|max:255"),
		apiwrite.F("server_validation_rate_limit_seconds", "required|integer|min:60|max:86400"),
		apiwrite.F("server_validation_max_failures_per_ip", "required|integer|min:1|max:1000"),
		apiwrite.F("server_validation_max_failures_per_team", "required|integer|min:1|max:10000"),
	}
	return rules
}()

// changeAdvanced saves the form. The Save button also normalizes the lists; a listbox saves them as they are.
func changeAdvanced(c *webauth.Context, submit bool) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	c.RenderAs(c.Path("settings.advanced"))
	form, err := advancedForm(c)
	if err != nil {
		if err := answer(c, err, ""); err != nil {
			return nil, err
		}
		return showAdvanced(c, nil, nil)
	}
	var fieldErrors inertia.Props
	var problems []string
	err = func() error {
		var hosts []string
		if submit {
			if hosts, err = normalizeAdvanced(form); err != nil {
				return err
			}
		}
		if messages := allowedIPsRule(nil, "", form.Get("allowed_ips")); messages != nil {
			fieldErrors = inertia.P("allowed_ips", messages[0])
			return webauth.Refusal(messages[0])
		}
		proxies, err := trustedProxies(apiwrite.String(form.Get("trusted_proxies")))
		if err != nil {
			return err
		}
		form.Set("trusted_proxies", proxies)
		return change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
			if submit && u.Cloud {
				if err := fillCloud(settings, form); err != nil {
					return err
				}
			}
			if err := fillAdvanced(settings, form, hosts, submit); err != nil {
				return err
			}
			if problems, err = chooseStorages(u, settings, form); err != nil {
				return err
			}
			return save(u, settings, settingsUpdated, "advanced")
		})
	}()
	if err := answer(c, err, "Settings updated!"); err != nil {
		return nil, err
	}
	if err == nil && problems != nil {
		notices := []inertia.Props{}
		for _, problem := range problems {
			notices = append(notices, webshell.Toast("warning", problem))
		}
		webshell.FlashToasts(c, notices...)
	}
	return showAdvanced(c, form, fieldErrors)
}

// normalizeAdvanced changes the form step by step, so a failed step keeps the result of the steps before it.
func normalizeAdvanced(form *apiwrite.Map) ([]string, error) {
	if errs := (apiwrite.Input{Map: form}).Validate(nil, advancedRules...); errs.Any() {
		return nil, webauth.Refusal(errs.Summary())
	}
	text := func(field string) string { return apiwrite.String(form.Get(field)) }
	form.Set("custom_dns_servers", dnsServers(text("custom_dns_servers")))
	form.Set("allowed_ips", phpvalue.Trim(strings.TrimSuffix(text("allowed_ips"), ",")))
	allowed, err := allowedIPs(text("allowed_ips"))
	if err != nil {
		return nil, err
	}
	form.Set("allowed_ips", allowed)
	hosts, err := webhookHosts(text("webhook_allowed_internal_hosts"))
	if err != nil {
		return nil, err
	}
	form.Set("webhook_allowed_internal_hosts", strings.Join(hosts, ","))
	return hosts, nil
}

// fillCloud sets the fields that only Coolify Cloud has. A saved key leaves the form.
func fillCloud(settings *apiwrite.Record, form *apiwrite.Map) error {
	for _, field := range advancedNumbers {
		if err := settings.Set(field, apiwrite.Int(form.Get(field))); err != nil {
			return err
		}
	}
	key := apiwrite.String(form.Get("domain_connect_private_key"))
	if !phpvalue.Truthy(key) {
		return nil
	}
	if err := settings.Set("domain_connect_private_key", domainconnect.NormalizeKey(phpvalue.Trim(key))); err != nil {
		return err
	}
	form.Set("domain_connect_private_key", nil)
	return nil
}

// fillAdvanced is UpdateAdvancedSettings::fill().
func fillAdvanced(settings *apiwrite.Record, form *apiwrite.Map, hosts []string, replaceHosts bool) error {
	for _, field := range append([]string{"custom_dns_servers", "allowed_ips"}, advancedSwitches...) {
		if err := settings.Set(field, form.Get(field)); err != nil {
			return err
		}
	}
	list := []any{}
	for _, host := range hosts {
		list = append(list, host)
	}
	if saved, ok := settings.Get("webhook_allowed_internal_hosts").([]any); ok && !replaceHosts {
		list = saved
	}
	if err := settings.Set("webhook_allowed_internal_hosts", list); err != nil {
		return err
	}
	var proxies, cdn any
	if text := apiwrite.String(form.Get("trusted_proxies")); text != "" {
		proxies = text
	}
	if text := apiwrite.String(form.Get("image_cdn_url")); phpvalue.Trim(text) != "" {
		cdn = strings.TrimRight(text, "/")
	}
	return settings.Fill(apiwrite.M("trusted_proxies", proxies, "image_cdn_url", cdn))
}

var leadingNumber = regexp.MustCompile(`^\s*[+-]?[0-9]+`)

// storageID is (int) str($value)->after('s3:').
func storageID(value string) int64 {
	if _, after, found := strings.Cut(value, "s3:"); found {
		value = after
	}
	id, _ := strconv.ParseInt(strings.TrimSpace(leadingNumber.FindString(value)), 10, 64)
	return id
}

// rootStorage finds a usable S3 storage of the root team. It commits, because the storage gets requests next.
func rootStorage(u *apiwrite.Unit, value, refusal string) (*backupstorage.Storage, error) {
	id := storageID(value)
	if value == "s3:"+strconv.FormatInt(id, 10) {
		if err := u.Commit(); err != nil {
			return nil, err
		}
		d := &live.Deps{DB: u.DB, Write: u.Service, HTTP: u.HTTP, Key: u.Crypt, Now: u.Now}
		list, err := backupstorage.Load(u.Ctx, d, "id", "id=$1 AND type='s3' AND team_id=0 AND is_usable", id)
		if err != nil || len(list) > 0 {
			return append(list, nil)[0], err
		}
	}
	return nil, webauth.Refusal(refusal)
}

// chooseStorages changes the storages of avatars, downloads and uploads. A refused storage goes back to the value that PHP
// shows. problems are the bucket rules that Coolify could not add.
func chooseStorages(u *apiwrite.Unit, settings *apiwrite.Record, form *apiwrite.Map) (problems []string, err error) {
	text := func(field string) string { return apiwrite.String(form.Get(field)) }
	if value := text("avatar_storage"); value == "local" {
		err = settings.Fill(apiwrite.M("avatar_storage_type", "local", "avatar_s3_storage_id", nil))
	} else {
		var storage *backupstorage.Storage
		if storage, err = rootStorage(u, value, "The selected avatar storage is not available."); err == nil {
			err = settings.Fill(apiwrite.M("avatar_storage_type", "s3", "avatar_s3_storage_id", storage.ID))
		}
	}
	if err != nil {
		return nil, err
	}

	const downloads, uploads = "file_download_s3_storage_id", "upload_s3_storage_id"
	if value := text("file_download_storage"); value == "stream" {
		if err := settings.Set(downloads, nil); err != nil {
			return nil, err
		}
	} else if settings.Get(downloads) == nil || storageID(value) != apiwrite.Int(settings.Get(downloads)) {
		storage, err := rootStorage(u, value, "The selected file download storage is not available.")
		if err != nil {
			form.Set("file_download_storage", "stream")
			return nil, err
		}
		err = backupstorage.RequirePrivateBucket(u.Ctx, u.HTTP, storage)
		if err == nil {
			err = backupstorage.AddDownloadRule(u.Ctx, u.HTTP, storage)
		}
		if err != nil {
			form.Set("file_download_storage", storageValue(settings, downloads, "stream"))
			return nil, webauth.Refusal(err.Error())
		}
		if err := settings.Set(downloads, storage.ID); err != nil {
			return nil, err
		}
	}

	if value := text("upload_storage"); value == "local" {
		return nil, settings.Set(uploads, nil)
	} else if settings.Get(uploads) == nil || storageID(value) != apiwrite.Int(settings.Get(uploads)) {
		storage, err := rootStorage(u, value, "The selected upload storage is not available.")
		if err == nil {
			if refused := backupstorage.RequirePrivateBucket(u.Ctx, u.HTTP, storage); refused != nil {
				err = webauth.Refusal(refused.Error())
			}
		}
		if err != nil {
			form.Set("upload_storage", storageValue(settings, uploads, "local"))
			return nil, err
		}
		instance, err := models.Of[models.InstanceSettings](settings)
		if err != nil {
			return nil, err
		}
		problems = backupstorage.PrepareUploads(u.Ctx, u.HTTP, storage, strings.TrimRight(notify.BaseURL(instance), "/"))
		return problems, settings.Set(uploads, storage.ID)
	}
	return nil, nil
}

// ClearDomainConnectKey removes the Domain Connect key. A self-hosted instance has none.
func ClearDomainConnectKey(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	c.RenderAs(c.Path("settings.advanced"))
	form, _ := advancedForm(c)
	if !c.Cloud() {
		return showAdvanced(c, form, nil)
	}
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := settings.Set("domain_connect_private_key", nil); err != nil {
			return err
		}
		return save(u, settings, settingsUpdated, "advanced")
	})
	if err == nil && form != nil {
		form.Set("domain_connect_private_key", nil)
	}
	if err := answer(c, err, "Domain Connect private key removed."); err != nil {
		return nil, err
	}
	return showAdvanced(c, form, nil)
}

var (
	colorSeparators = regexp.MustCompile(`[\s\v,]+`)
	hexColor        = regexp.MustCompile(`^#?([a-fA-F0-9]{3}|[a-fA-F0-9]{6})$`)
)

// normalizeTheme is ValidCustomTheme::normalize().
func normalizeTheme(code string) (string, bool) {
	if len(code) > 255 {
		return "", false
	}
	colors := slices.DeleteFunc(colorSeparators.Split(code, -1), func(color string) bool { return color == "" })
	if len(colors) != 4 {
		return "", false
	}
	for i, color := range colors {
		match := hexColor.FindStringSubmatch(color)
		if match == nil {
			return "", false
		}
		hex := strings.ToLower(match[1])
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		colors[i] = "#" + hex
	}
	return strings.Join(colors, ","), true
}

// SaveCustomTheme saves the default theme of the instance. An empty code removes it.
func SaveCustomTheme(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	code, isText := c.Input["code"].(string)
	theme, valid := normalizeTheme(code)
	if c.Input["code"] != nil && !(isText && valid) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", inertia.P("custom_theme", "The custom theme must be four hex colors, separated by commas.")))
	}
	var saved any
	message := "Default theme removed."
	if valid {
		saved, message = theme, "Default theme saved."
	}
	err := read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		if err := models.Update(u.Ctx, settings, apiwrite.M("custom_theme", saved)); err != nil {
			return err
		}
		return u.Audit(settingsUpdated, apiwrite.M("team_id", nil, "resource", "instance", "section", "appearance", "changed_fields", []string{"custom_theme"}))
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("customTheme", saved, "toast", webshell.HtmlToast("success", message)))
}

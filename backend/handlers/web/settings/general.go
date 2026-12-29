package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/database"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/instancesettings"
	"app/internal/proxy"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// generalFields are the fields of the form in the order of SaveInstanceSettings::RULES. The port range is not in the form.
var generalFields = []string{"fqdn", "is_dashboard_force_https_enabled", "instance_name", "public_ipv4", "public_ipv6", "instance_timezone", "dev_helper_version"}

var generalRules = []apiwrite.FieldRules{
	apiwrite.F("fqdn", "nullable|string|max:255|url"),
	apiwrite.F("is_dashboard_force_https_enabled", "boolean"),
	apiwrite.F("public_port_min", "required|integer|min:1025|max:65535"),
	apiwrite.F("public_port_max", "required|integer|min:1025|max:65535"),
	apiwrite.F("instance_name", "nullable|string|max:255"),
	apiwrite.F("public_ipv4", "nullable|ipv4"),
	apiwrite.F("public_ipv6", "nullable|ipv6"),
	apiwrite.F("instance_timezone", "required|string|timezone"),
	apiwrite.F("dev_helper_version", "nullable", "string", "max:128", `regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/`),
}

var generalMessages = apiwrite.Messages{
	"fqdn.url":                 "Invalid instance URL.",
	"fqdn.max":                 "URL must not exceed 255 characters.",
	"dev_helper_version.regex": "Dev helper version must match Docker tag format (alphanumeric, _, ., -; first char cannot be . or -).",
}

const dnsHelp = "<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help."

// General shows the general settings.
func General(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	return showGeneral(c, []any{})
}

func showGeneral(c *webauth.Context, conflicts []any) (*webauth.Response, error) {
	var form inertia.Props
	err := read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		form = inertia.P(
			"fqdn", settings.FQDN, "is_dashboard_force_https_enabled", settings.IsDashboardForceHTTPSEnabled, "instance_name", settings.InstanceName,
			"public_ipv4", settings.PublicIPv4, "public_ipv6", settings.PublicIPv6, "instance_timezone", settings.InstanceTimezone,
			"dev_helper_version", settings.DevHelperVersion,
		)
		_, err := localhost(u)
		return err
	})
	if err != nil {
		return nil, err
	}
	var helper any
	if c.App.Env == "local" {
		version, err := pinnedHelper()
		if err != nil {
			return nil, err
		}
		helper = inertia.P("defaultVersion", version)
	}
	props := inertia.P(
		"title", "Settings | Coolify", "settings", form, "timezones", apiwrite.Timezones(), "devHelper", helper, "domainConflicts", conflicts,
		"urls", inertia.P("save", c.Path("settings.index.save"), "detectPublicIps", c.Path("settings.index.detect-public-ips")),
	)
	// Development shows which runtime and database serve the instance. PHP sends no such property.
	if c.App.Env == "local" {
		store := "PostgreSQL"
		if database.IsSQLite(config.Get().Database.URL) {
			store = "SQLite"
		}
		props = props.With("devRuntime", inertia.P("database", store))
	}
	return c.Render("Settings/Index", props)
}

// SaveGeneral saves the form of the general settings.
func SaveGeneral(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	c.RenderAs(c.Path("settings.index"))
	conflicts, warning := []any{}, ""
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		values, submitted := apiwrite.M(), c.Form()
		for _, field := range generalFields {
			values.Set(field, submitted.Get(field))
		}
		for _, field := range []string{"public_port_min", "public_port_max"} {
			values.Set(field, settings.Get(field))
		}
		if zone, ok := values.Get("instance_timezone").(string); !ok || apiwrite.Timezone(zone) == nil {
			return webauth.Refusal("Invalid timezone.")
		}
		if apiwrite.Int(values.Get("public_port_min")) > apiwrite.Int(values.Get("public_port_max")) {
			return errNothing
		}
		server, err := localhost(u)
		if missing := (*webauth.Abort)(nil); errors.As(err, &missing) {
			return webauth.Refusal(missing.Message)
		} else if err != nil {
			return err
		}
		if errs := (apiwrite.Input{Map: values}).Validate(generalMessages, generalRules...); errs.Any() {
			return webauth.Refusal(errs.Summary())
		}
		if address := apiwrite.String(values.Get("fqdn")); address != "" && address != "0" {
			if _, err := php.NewURL(address); err != nil {
				return webauth.Refusal(err.Error())
			}
			if server != nil && apiwrite.Bool(settings.Get("is_dns_validation_enabled")) {
				guidance, err := dns.New(u).Mismatch(address, server)
				if err != nil {
					return err
				}
				if guidance != "" {
					warning = "Validating DNS failed.<br><br>" + guidance + dnsHelp
				}
			}
			if !submitted.Boolean("forceSaveDomains", false) {
				if conflicts, err = domains.InstanceConflicts(u, address, viewer{c}); err != nil {
					return err
				}
				if len(conflicts) > 0 {
					return errNothing
				}
			}
		}
		for _, rule := range generalRules {
			if err := settings.Set(rule.Name, values.Get(rule.Name)); err != nil {
				return err
			}
		}
		if err := save(u, settings, settingsUpdated, "general"); err != nil {
			return err
		}
		return applyDashboardAddress(u)
	})
	success := "Instance settings updated successfully!"
	if warning != "" && (err == nil || err == errNothing) {
		webshell.FlashToast(c, webshell.HtmlToast("error", warning))
		success = ""
	}
	if err == errNothing {
		err, success = nil, ""
	}
	if err := answer(c, err, success); err != nil {
		return nil, err
	}
	return showGeneral(c, conflicts)
}

// errNothing rolls back without a message.
var errNothing = webauth.Refusal("nothing was saved")

// viewer finds what the user may see in the teams of other resources.
type viewer struct{ c *webauth.Context }

func (v viewer) Sees(p domains.Place) (bool, error) {
	allowed, err := v.c.AccessTo(p.Team)
	return err == nil && allowed.Allows("read", p.Project, p.Environment, p.Resource), err
}

func (v viewer) Link(kind string, p domains.Place) string {
	return v.c.RouteURL("project."+kind+".configuration", "project_uuid", p.Project, "environment_uuid", p.Environment, kind+"_uuid", p.Resource)
}

// applyDashboardAddress commits and writes the proxy routes of the dashboard to the localhost server. The saved settings stay
// when the server refuses them.
func applyDashboardAddress(u *apiwrite.Unit) error {
	if u.Cloud {
		return nil
	}
	if err := u.Commit(); err != nil {
		return err
	}
	server, err := serverstate.Load(u.Ctx, u.DB, 0)
	if err != nil {
		return err
	}
	env := &serverstate.Env{DB: u.DB, Remote: u.Remote, Write: u.Service, Now: u.Now, Cloud: u.Cloud}
	if err := (proxy.Files{Env: env, Server: server}).SetupDashboard(u.Ctx); err != nil {
		return err
	}
	return nil
}

// DetectPublicIPs saves the public addresses of this host.
func DetectPublicIPs(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	c.RenderAs(c.Path("settings.index"))
	found := instancesettings.PublicAddresses(c)
	var list []string
	for _, address := range found {
		if address != "" {
			list = append(list, address)
		}
	}
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if list == nil {
			return webauth.Refusal("Could not detect a public IP address.")
		}
		for i, field := range []string{"public_ipv4", "public_ipv6"} {
			if found[i] == "" {
				continue
			}
			if err := settings.Set(field, found[i]); err != nil {
				return err
			}
		}
		return save(u, settings, settingsUpdated, "general")
	})
	if err := answer(c, err, "Detected "+strings.Join(list, " and ")+"."); err != nil {
		return nil, err
	}
	return showGeneral(c, []any{})
}

// pinnedHelper is config('constants.coolify.helper_version').
func pinnedHelper() (string, error) {
	raw, err := os.ReadFile(filepath.Join(webshell.Directories.Root, "upstream.json"))
	if err != nil {
		return "", err
	}
	value, err := apiwrite.Decode(raw)
	pins, _ := value.(*apiwrite.Map)
	helpers, _ := pins.Get("helper").(*apiwrite.Map)
	if helpers.Len() == 0 {
		return "", err
	}
	pin, _ := helpers.Get(helpers.Keys()[0]).(*apiwrite.Map)
	return apiwrite.String(pin.Get("version")), nil
}

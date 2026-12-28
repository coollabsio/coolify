package servers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/cloudservers"
	"app/internal/inertia"
	"app/internal/serversetup"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

const overServerLimit = "You have reached the server limit for your subscription."

// newServerToken is ServerCreateController::cloudToken(): the provider token of the URL, which must be one of the
// session team, and the page must be open for that team. The middleware checked that the user is an admin.
func newServerToken(c *webauth.Context, u *apiwrite.Unit) (newServerKind, *models.CloudProviderToken, error) {
	kind, ok := newServerKindOf(c.Params["type"])
	if !ok {
		return kind, nil, webauth.NotFound
	}
	if errors.Is(openedForTeam(c), switchedTeam) {
		return kind, nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	tokens, err := models.List[models.CloudProviderToken](u.Ctx, "id", "team_id=$1 AND provider=$2 AND uuid=$3", c.Team.ID, kind.provider, c.Params["token_uuid"])
	if err == nil && len(tokens) == 0 {
		err = webauth.Missing("CloudProviderToken")
	}
	if err != nil {
		return kind, nil, err
	}
	return kind, tokens[0], nil
}

// CreateProviderData is ServerCreateController::providerData(): the lists of the provider account for the form.
func CreateProviderData(c *webauth.Context) (*webauth.Response, error) {
	var kind newServerKind
	var secret string
	err := c.Write(func(u *apiwrite.Unit) error {
		of, token, err := newServerToken(c, u)
		if err != nil {
			return err
		}
		kind, secret = of, token.Token.Text(u.Crypt)
		return nil
	})
	if err != nil {
		return nil, err
	}
	lists, err := cloudprovider.PageLists(c, c.App.Write.HTTP, kind.provider, secret)
	if err != nil {
		message, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		if prefix := kind.label + " API error: "; kind.route != "hostinger" && !strings.HasPrefix(message, prefix) {
			message = prefix + message
		}
		return toasts(c, inertia.P("error", message), toast{kind: "error", html: serversetup.EscapeHTML(message)})
	}
	data, err := apiwrite.Encode(lists)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("provider", kind.label, "data", json.RawMessage(data)))
}

// newServerFields maps the fields of the page to those of the API.
var newServerFields = map[string]map[string]string{
	"hetzner": {"selected_location": "location", "selected_image": "image", "selected_server_type": "server_type", "selectedHetznerSshKeyIds": "hetzner_ssh_key_ids",
		"selectedHetznerFirewallIds": "hetzner_firewall_ids", "selectedHetznerNetworkIds": "hetzner_network_ids", "enable_ipv4": "enable_ipv4", "enable_ipv6": "enable_ipv6",
		"enable_backups": "enable_backups", "cloud_init_script": "cloud_init_script"},
	"vultr": {"selected_region": "region", "selected_plan": "plan", "selected_os_id": "os_id", "selectedVultrSshKeyIds": "vultr_ssh_key_ids", "enable_ipv6": "enable_ipv6",
		"disable_public_ipv4": "disable_public_ipv4", "cloud_init_script": "cloud_init_script"},
	"digitalocean": {"selected_region": "region", "selected_image": "image", "selected_size": "size", "selectedDigitalOceanSshKeyIds": "digitalocean_ssh_key_ids",
		"enable_ipv6": "enable_ipv6", "monitoring": "monitoring", "cloud_init_script": "cloud_init_script"},
	"hostinger": {"selected_data_center_id": "data_center_id", "selected_template_id": "template_id", "selected_price_id": "item_id", "enable_backups": "enable_backups",
		"selected_public_key_ids": "public_key_ids", "selected_post_install_script_id": "post_install_script_id"},
}

// newServerRules is Provision<provider>Server::rules().
func newServerRules(c *webauth.Context, provider string) []apiwrite.FieldRules {
	own := func(table, message string) apiwrite.RuleFunc {
		return func(_ *apiwrite.Validation, _ string, value any) []string {
			id, err := strconv.ParseInt(apiwrite.String(value), 10, 64)
			if err != nil {
				return nil // The integer rule has a message for it.
			}
			var found bool
			if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE id=$1 AND team_id=$2)`, id, c.Team.ID).Scan(&found); err == nil && found {
				return nil
			}
			return []string{message}
		}
	}
	f := apiwrite.F
	rules := []apiwrite.FieldRules{f("server_name", "required", "string", "max:253", apiwrite.RuleFunc(apiwrite.ValidHostname))}
	switch provider {
	case "hetzner":
		rules = append(rules, f("selected_location", "required|string"), f("selected_image", "required|integer"), f("selected_server_type", "required|string"))
	case "vultr":
		rules = append(rules, f("selected_region", "required|string"), f("selected_plan", "required|string"), f("selected_os_id", "required|integer"))
	case "digitalocean":
		rules = append(rules, f("selected_region", "required|string"), f("selected_image", "required"), f("selected_size", "required|string"))
	case "hostinger":
		rules = append(rules, f("selected_data_center_id", "required|integer"), f("selected_template_id", "required|integer"), f("selected_price_id", "required|string"))
	}
	rules = append(rules, f("private_key_id", "required", "integer", own("private_keys", "The selected private key id is invalid.")))
	switch provider {
	case "hetzner":
		for _, list := range []string{"selectedHetznerSshKeyIds", "selectedHetznerFirewallIds", "selectedHetznerNetworkIds"} {
			rules = append(rules, f(list, "nullable|array"), f(list+".*", "integer"))
		}
		rules = append(rules, f("enable_ipv4", "required|boolean"), f("enable_ipv6", "required|boolean"), f("enable_backups", "required|boolean"))
	case "vultr":
		rules = append(rules, f("selectedVultrSshKeyIds", "nullable|array"), f("selectedVultrSshKeyIds.*", "string"), f("enable_ipv6", "required|boolean"),
			f("disable_public_ipv4", "required|boolean"))
	case "digitalocean":
		rules = append(rules, f("selectedDigitalOceanSshKeyIds", "nullable|array"), f("selectedDigitalOceanSshKeyIds.*", "integer"), f("enable_ipv6", "required|boolean"),
			f("monitoring", "required|boolean"))
	case "hostinger":
		return append(rules, f("enable_backups", "required|boolean"), f("selected_public_key_ids", "array"), f("selected_public_key_ids.*", "integer"),
			f("selected_post_install_script_id", "nullable|integer"))
	}
	if provider != "vultr" {
		rules = append(rules, f("show_cloud_init_script", "boolean"))
	}
	return append(rules, f("cloud_init_script", "nullable", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)), f("save_cloud_init_script", "boolean"),
		f("cloud_init_script_name", "nullable|string|max:255"),
		f("selected_cloud_init_script_id", "nullable", "integer", own("cloud_init_scripts", "The selected selected cloud init script id is invalid.")))
}

var listItem = regexp.MustCompile(`\.\d+$`)

// newServerErrors answers with the first error of each field. A list shows the errors of its items too.
func newServerErrors(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	out := inertia.P()
	for _, field := range errs.Fields() {
		if name := listItem.ReplaceAllString(field, ""); out.Get(name) == nil {
			out = append(out, inertia.P(name, errs.FirstOf(field))...)
		}
	}
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", out))
}

// typedField is the value that a rule describes, and integers in the lists of ids.
func typedField(in apiwrite.Input, rules []apiwrite.FieldRules, name string) any {
	value := in.Get(name)
	has := func(field, rule string) bool {
		return slices.ContainsFunc(rules, func(r apiwrite.FieldRules) bool {
			text, _ := r.Rules[len(r.Rules)-1].(string)
			return r.Name == field && slices.Contains(strings.Split(text, "|"), rule)
		})
	}
	switch list, isList := value.([]any); {
	case value == nil:
		return nil
	case has(name, "boolean"):
		return in.Boolean(name, false)
	case has(name, "integer"):
		return apiwrite.Int(value)
	case isList && has(name+".*", "integer"):
		ids := make([]any, len(list))
		for i, id := range list {
			ids[i] = apiwrite.Int(id)
		}
		return ids
	}
	return value
}

// CreateCloudStore is ServerCreateController::storeCloud(): it buys a server and adds it to Coolify.
func CreateCloudStore(c *webauth.Context) (*webauth.Response, error) {
	var answer *webauth.Response
	var server *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) error {
		kind, token, err := newServerToken(c, u)
		if err != nil {
			return err
		}
		form, rules := c.Form(), newServerRules(c, kind.provider)
		if errs := form.Validate(nil, rules...); errs.Any() {
			answer, err = newServerErrors(c, errs)
			return err
		}
		in := apiwrite.Input{Map: apiwrite.M()}
		for page, field := range newServerFields[kind.provider] {
			in.Set(field, typedField(form, rules, page))
		}
		problems, err := newServerProblems(c, kind.provider, in, token)
		if err != nil {
			return err
		}
		if len(problems) > 0 {
			answer, err = c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", problems))
			return err
		}
		reached, err := u.ServerLimitReached(c.Team.ID)
		if err != nil {
			return err
		}
		if reached {
			return webaction.Refusal(overServerLimit)
		}
		key, err := models.Load[models.PrivateKey](u.Ctx, "team_id=$1 AND id=$2", c.Team.ID, apiwrite.Int(form.Get("private_key_id")))
		if err == nil && key == nil {
			err = webauth.Missing("PrivateKey")
		}
		if err != nil {
			return err
		}
		page := cloudservers.Page{Provider: kind.provider, Name: form.Text("server_name"), Token: token, Key: key, Input: in, ScanImages: c.Input["scan_images"] == "on"}
		if form.Boolean("save_cloud_init_script", false) {
			if name := form.Text("cloud_init_script_name"); apiwrite.Bool(name) {
				page.SaveScript = name
			}
		}
		server, err = page.Order(&apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()})
		if cloudservers.LimitReached(err) {
			if kind.route == "hetzner" {
				return webaction.Refusal(overServerLimit)
			}
			return webaction.Refusal("Server limit reached for your subscription.")
		}
		return err
	})
	if err != nil {
		return newServerFailure(c, err)
	}
	if answer != nil {
		return answer, nil
	}
	if c.Team.ShowBoarding {
		if err := c.RefreshTeam(); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("server.show", "server_uuid", server.UUID())))
}

func newServerFailure(c *webauth.Context, err error) (*webauth.Response, error) {
	if gone, ok := errors.AsType[*cloudservers.NotOffered](err); ok {
		pageField := map[string]string{}
		for page, field := range newServerFields["hostinger"] {
			pageField[field] = page
		}
		out := inertia.P()
		for _, field := range gone.Errors.Fields() {
			out = append(out, inertia.P(pageField[field], gone.Errors.FirstOf(field))...)
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", out))
	}
	if paid, ok := errors.AsType[*cloudservers.PurchaseNotSaved](err); ok {
		log.Printf("the Hostinger VPS %d was purchased but could not be saved for the team %d: %v", paid.ID, c.Team.ID, paid.Cause)
		shown := []toast{{kind: "error", html: serversetup.EscapeHTML(paid.Error())}}
		if text, ok := webaction.Escaped(paid.Cause); ok {
			shown = append(shown, toast{kind: "error", html: text})
		}
		return toasts(c, nil, shown...)
	}
	if abort, ok := errors.AsType[*webauth.Abort](err); ok {
		return nil, abort
	}
	return toastFailure(c, err, nil)
}

// newServerProblems is ServerCreateController::providerFieldErrors(): the errors that the rules cannot find.
func newServerProblems(c *webauth.Context, provider string, in apiwrite.Input, token *models.CloudProviderToken) (inertia.Props, error) {
	switch provider {
	case "hetzner":
		types, err := cloudprovider.NewHetzner(c.App.Write.HTTP, token.Token.Text(c.App.Crypt)).ServerTypes(c, nil, true)
		if err != nil {
			return nil, err
		}
		if cloudprovider.OutOfStock(types, in.Text("server_type"), in.Text("location")) {
			return inertia.P("selected_server_type", "This server type is out of stock in the selected location. Select a different server type or location."), nil
		}
		if in.Get("enable_ipv4") != true && in.Get("enable_ipv6") != true {
			const text = "Enable at least one public IP protocol."
			return inertia.P("enable_ipv4", text, "enable_ipv6", text), nil
		}
	case "vultr":
		if in.Get("disable_public_ipv4") == true && in.Get("enable_ipv6") != true {
			return inertia.P("enable_ipv6", "Enable IPv6 when disabling public IPv4."), nil
		}
	}
	return nil, nil
}

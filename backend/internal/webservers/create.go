package webservers

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/webauth"
	"app/internal/webcredentials"
)

type newServerKind struct{ route, provider, label string }

var newServerKinds = []newServerKind{
	{"hetzner", "hetzner", "Hetzner"}, {"vultr", "vultr", "Vultr"}, {"digital-ocean", "digitalocean", "DigitalOcean"}, {"hostinger", "hostinger", "Hostinger"},
}

func newServerKindOf(route string) (kind newServerKind, ok bool) {
	i := slices.IndexFunc(newServerKinds, func(k newServerKind) bool { return k.route == route })
	if i < 0 {
		return kind, false
	}
	return newServerKinds[i], true
}

// CreatePage is ServerCreateController::show(). The middleware checked that the user is an admin of the team.
func CreatePage(c *webauth.Context) (*webauth.Response, error) {
	return createPage(c, c.Params["type"], c.Params["token_uuid"], nil)
}

func createPage(c *webauth.Context, route, token string, errors inertia.Props) (*webauth.Response, error) {
	kind, atProvider := newServerKindOf(route)
	urls := inertia.P("create", c.Path("server.create"))
	for _, method := range []string{"manual", "hetzner", "vultr", "digital-ocean", "hostinger"} {
		urls = append(urls, inertia.P(method, c.Path("server.create.type", "type", method))...)
	}
	var limit, scan bool
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		if limit, err = u.ServerLimitReached(c.Team.ID); err != nil {
			return err
		}
		return u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(scan_images_on_new_servers,false) FROM teams WHERE id=$1`, c.Team.ID).Scan(&scan)
	}); err != nil {
		return nil, err
	}
	scanImages := "off"
	if scan {
		scanImages = "on"
	}
	var shownType, manual, cloud any
	var err error
	switch {
	case route == "manual":
		shownType = route
		manual, err = manualProps(c, scanImages)
	case atProvider:
		shownType = route
		cloud, err = cloudProps(c, kind, token, scanImages)
	}
	if err != nil {
		return nil, err
	}
	return c.Render("Server/Create", withErrors(inertia.P(
		"title", "New Server | Coolify", "type", shownType, "limitReached", limit, "canViewProviders", c.Team.Admin(), "hetznerLogo", c.URL("svgs/hetzner.svg"),
		"subscriptionUrl", c.Path("subscription.show"), "urls", urls, "manual", manual, "cloud", cloud), errors))
}

func manualProps(c *webauth.Context, scanImages string) (any, error) {
	keys, err := keyOptions(c, "")
	if err != nil {
		return nil, err
	}
	name, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	return inertia.P("privateKeys", keys, "defaults", inertia.P("name", name, "scanImages", scanImages), "canCreatePrivateKey", c.Team.Admin(), "teamId", c.Team.ID,
		"urls", append(inertia.P("store", c.Path("server.create.manual.store")), newKeyURLs(c)...)), nil
}

func newKeyURLs(c *webauth.Context) inertia.Props {
	return inertia.P("privateKeyStore", c.Path("server.create.private-key.store"), "privateKeyInspect", c.Path("server.create.private-key.inspect"),
		"privateKeyGenerate", c.Path("server.create.private-key.generate"))
}

// sshKeys limits keyOptions to the keys for servers, without the one of the instance.
const sshKeys = " AND NOT is_git_related AND id<>0"

func keyOptions(c *webauth.Context, only string) ([]inertia.Props, error) {
	return named(c, "value", "label", `SELECT id,name FROM private_keys WHERE team_id=$1`+only+` ORDER BY id`)
}

// named lists the ids and names of records of the session team.
func named(c *webauth.Context, id, label, query string) ([]inertia.Props, error) {
	rows, err := c.App.DB.QueryContext(c, query, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inertia.Props{}
	for rows.Next() {
		var key int64
		var name string
		if err := rows.Scan(&key, &name); err != nil {
			return nil, err
		}
		out = append(out, inertia.P(id, key, label, name))
	}
	return out, rows.Err()
}

func cloudProps(c *webauth.Context, kind newServerKind, chosen, scanImages string) (any, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT uuid,name,description FROM cloud_provider_tokens WHERE team_id=$1 AND provider=$2 ORDER BY id`, c.Team.ID, kind.provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens, selected := []inertia.Props{}, ""
	for rows.Next() {
		var uuid string
		var name, description *string
		if err := rows.Scan(&uuid, &name, &description); err != nil {
			return nil, err
		}
		if chosen != "" && uuid == chosen {
			selected = uuid
		}
		tokens = append(tokens, inertia.P("uuid", uuid, "name", name, "description", description, "url", c.Path("server.create.token", "type", kind.route, "token_uuid", uuid)))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	var form any
	if selected != "" {
		if form, err = cloudForm(c, kind, selected, scanImages); err != nil {
			return nil, err
		}
	}
	return inertia.P("type", kind.route, "provider", kind.provider, "providerLabel", kind.label, "teamId", c.Team.ID, "tokens", tokens,
		"tokenStoreUrl", c.Path("server.create.token.store", "type", kind.route), "selectAnotherTokenUrl", c.Path("server.create.type", "type", kind.route), "form", form), nil
}

func cloudForm(c *webauth.Context, kind newServerKind, token, scanImages string) (any, error) {
	keys, err := keyOptions(c, sshKeys)
	if err != nil {
		return nil, err
	}
	scripts := []inertia.Props{}
	if kind.route != "hostinger" {
		if scripts, err = named(c, "id", "name", `SELECT id,name FROM cloud_init_scripts WHERE team_id=$1 ORDER BY id`); err != nil {
			return nil, err
		}
	}
	name, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	link := func(route string, more ...string) string {
		return c.Path("server.create."+route, append([]string{"type", kind.route, "token_uuid", token}, more...)...)
	}
	return inertia.P("serverName", name, "scanImages", scanImages, "privateKeys", keys, "cloudInitScripts", scripts, "urls", append(inertia.P(
		"data", link("provider-data"), "store", link("cloud.store"), "cloudInitScript", link("cloud-init-script", "id", "__id__")), newKeyURLs(c)...)), nil
}

// CreateKeyGenerate is ServerCreateController::generatePrivateKey().
func CreateKeyGenerate(c *webauth.Context) (*webauth.Response, error) {
	kind, _ := c.Input["type"].(string)
	key, err := webcredentials.GenerateKey(c, kind, c.Team.ID)
	return newKeyAnswer(c, key, err)
}

// CreateKeyInspect is ServerCreateController::inspectPrivateKey().
func CreateKeyInspect(c *webauth.Context) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, webcredentials.InspectKey(c.Input["value"]))
}

// CreateKeyStore is ServerCreateController::storePrivateKey().
func CreateKeyStore(c *webauth.Context) (*webauth.Response, error) {
	in := webcredentials.KeyInput(c)
	if errs := webcredentials.CheckKey(in); errs.Any() {
		return fieldErrors(c, errs)
	}
	if err := openedForTeam(c); err != nil {
		return newKeyAnswer(c, nil, err)
	}
	key, err := webcredentials.CreateKey(c, in, c.Team.ID)
	return newKeyAnswer(c, key, err)
}

func newKeyAnswer(c *webauth.Context, key *apiwrite.Record, err error) (*webauth.Response, error) {
	if err != nil {
		return toastFailure(c, err, inertia.P())
	}
	keys, err := keyOptions(c, sshKeys)
	if err != nil {
		return nil, err
	}
	return toasts(c, inertia.P("privateKeys", keys, "selectedId", key.ID()), toast{kind: "success", html: "Private key created successfully."})
}

func fieldErrors(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", invalidForm{errs}.first()))
}

var manualMessages = sync.OnceValue(func() apiwrite.Messages {
	all := apiwrite.Messages{}
	maps.Copy(all, apiwrite.MessagesOf("combinedMessages()"))
	maps.Copy(all, apiwrite.Messages{
		"private_key_id.integer": "The Private Key field must be an integer.", "ip.required": "The IP Address/Domain is required.", "ip.string": "The IP Address/Domain must be a string.",
		"user.required": "The User field is required.", "user.string": "The User field must be a string.",
	})
	maps.Copy(all, apiwrite.MessagesOf("serverUsernameMessages()"))
	maps.Copy(all, apiwrite.Messages{
		"port.required": "The Port field is required.", "port.integer": "The Port field must be an integer.", "port.between": "The Port field must be between 1 and 65535.",
		"server_role.required": "The Server Role field is required.", "server_role.in": "The selected Server Role is invalid.",
	})
	return all
})

// ownKey is Rule::exists() for a private key of the session team. A value that is no integer has its own message.
func ownKey(c *webauth.Context) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, _ string, value any) []string {
		id, err := strconv.ParseInt(apiwrite.String(value), 10, 64)
		if err != nil {
			return nil
		}
		var found bool
		if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM private_keys WHERE id=$1 AND team_id=$2)`, id, c.Team.ID).Scan(&found); err == nil && found {
			return nil
		}
		return []string{"The selected Private Key is invalid."}
	}
}

// CreateManualStore is ServerCreateController::storeManual() with CreateManualServer.
func CreateManualStore(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	errs := in.Validate(manualMessages(), apiwrite.F("private_key_id", "nullable", "integer", ownKey(c)),
		apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("ip", "required", "string", apiwrite.RuleFunc(apiwrite.ValidServerIP)), apiwrite.F("user", apiwrite.RulesOf("serverUsernameRules()")...),
		apiwrite.F("port", "required|integer|between:1,65535"), apiwrite.F("server_role", "required", "in:deployment,build,both"))
	if errs.Any() {
		return fieldErrors(c, errs)
	}
	ip, port, role := remote.NormalizeIP(in.Text("ip")), apiwrite.Int(in.Get("port")), in.Text("server_role")
	var server *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) error {
		used, err := servers.EndpointInUse(u, ip, port, nil)
		switch {
		case err != nil:
			return err
		case used:
			return Refusal("A server with this IP/Domain and SSH port already exists.")
		case in.Get("private_key_id") == nil:
			return Refusal("You must select a private key")
		}
		if server, err = u.CreateServerWithinLimit(c.Team.ID, apiwrite.M("name", in.Get("name"), "description", in.Get("description"), "ip", ip, "user", in.Get("user"),
			"port", port, "team_id", c.Team.ID, "private_key_id", apiwrite.Int(in.Get("private_key_id")))); err != nil {
			return err
		}
		if server == nil {
			return Refusal("You have reached the server limit for your subscription.")
		}
		proxy := apiwrite.ServerProxy(server)
		proxy.Set("status", "exited")
		proxy.Set("type", "TRAEFIK")
		if err := server.Set("proxy", proxy); err != nil {
			return err
		}
		if err := u.Save(server); err != nil {
			return err
		}
		settings, err := u.ServerSettings(server.ID())
		if err != nil {
			return err
		}
		if err := settings.Fill(apiwrite.M("server_role", role, "is_build_server", role == "build")); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		if c.Input["scan_images"] != "on" {
			return nil
		}
		if err := settings.Set("is_image_scan_enabled", true); err != nil {
			return err
		}
		return u.SaveQuietly(settings)
	})
	if err != nil {
		return toastFailure(c, err, inertia.P("ip", ip))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("server.show", "server_uuid", server.UUID())))
}

// CreateTokenStore is ServerCreateController::storeToken().
func CreateTokenStore(c *webauth.Context) (*webauth.Response, error) {
	kind, ok := newServerKindOf(c.Params["type"])
	if !ok {
		return nil, webauth.NotFound
	}
	again := func(errors inertia.Props) (*webauth.Response, error) {
		c.RenderAs(c.Path("server.create.type", "type", kind.route))
		return createPage(c, kind.route, "", errors)
	}
	form := c.Form()
	in := apiwrite.Input{Map: apiwrite.M("provider", kind.provider, "token", form.Get("token"), "name", form.Get("name"), "description", form.Get("description"))}
	if errs := webcredentials.CheckCloudToken(in); errs.Any() {
		return again(invalidForm{errs}.first())
	}
	var token *apiwrite.Record
	err := openedForTeam(c)
	if err == nil {
		token, err = webcredentials.CreateCloudToken(c, in, c.Team.ID)
	}
	if err != nil {
		if !flashFailure(c, err) {
			return nil, err
		}
		return again(nil)
	}
	if token == nil {
		Toast(c, "error", "Invalid API token. Please check your token and try again.")
		return again(nil)
	}
	c.Flash("tokenAdded", token.ID())
	Toast(c, "success", "Cloud provider token added successfully.")
	return c.Redirect(c.Path("server.create.token", "type", kind.route, "token_uuid", token.UUID())), nil
}

// CreateCloudInitScript is ServerCreateController::cloudInitScript(): a saved script of the session team.
func CreateCloudInitScript(c *webauth.Context) (response *webauth.Response, err error) {
	kind, ok := newServerKindOf(c.Params["type"])
	if !ok {
		return nil, webauth.NotFound
	}
	if errors.Is(openedForTeam(c), switchedTeam) {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		tokens, err := u.List("cloud_provider_token", "id", "team_id=$1 AND provider=$2 AND uuid=$3", c.Team.ID, kind.provider, c.Params["token_uuid"])
		if err != nil {
			return err
		}
		if len(tokens) == 0 {
			return webauth.Missing("CloudProviderToken")
		}
		id, err := strconv.ParseInt(c.Params["id"], 10, 64)
		if err != nil {
			return webauth.Missing("CloudInitScript")
		}
		scripts, err := u.List("cloud_init_script", "id", "team_id=$1 AND id=$2", c.Team.ID, id)
		if err != nil {
			return err
		}
		if len(scripts) == 0 {
			return &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [App\Models\CloudInitScript] ` + c.Params["id"]}
		}
		response, err = c.JSON(http.StatusOK, inertia.P("name", scripts[0].Get("name"), "script", scripts[0].Get("script")))
		return err
	})
	return response, err
}

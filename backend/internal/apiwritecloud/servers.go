package apiwritecloud

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apikeys"
	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/handoff"
)

const (
	placeholderIP = "1.2.3.4" // Server::PLACEHOLDER_IP
	// slowReply is longer than the longest wait for a provider.
	slowReply = 10 * time.Minute

	scriptNeedsDeploy     = "A cloud-init script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission."
	validationNeedsDeploy = "Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission."
)

var errServerLimit = errors.New("server limit reached")

// order is one request for a new server.
type order struct {
	*apiwrite.Call
	in       apiwrite.Input
	provider string
	name     string // Lower case, for RFC 1123.
	validate bool
	token    *apiwrite.Record
	key      *apiwrite.Record
	page     *Page // nil for the API
}

// kind holds what differs between the providers before the order.
type kind struct {
	rules []apiwrite.FieldRules
	// root are the fields that run code as root on the new server.
	root       []string
	rootReason string
	// check runs after the defaults and before the lookups.
	check  func(o *order) error
	create func(o *order) (*apiwrite.Response, error)
}

func serverRules(more ...apiwrite.FieldRules) []apiwrite.FieldRules {
	return slices.Concat(tokenRules, more, []apiwrite.FieldRules{apiwrite.F("instant_validate", "nullable|boolean")})
}

var (
	nameRule   = apiwrite.F("name", "nullable", "string", "max:253", apiwrite.RuleFunc(apiwrite.ValidHostname))
	keyRule    = apiwrite.F("private_key_uuid", "required|string")
	scriptRule = apiwrite.F("cloud_init_script", "nullable", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml))
)

var kinds = map[string]kind{
	"hetzner": {
		rules: serverRules(
			apiwrite.F("location", "required|string"), apiwrite.F("server_type", "required|string"), apiwrite.F("image", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_ipv4", "nullable|boolean"), apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("enable_backups", "nullable|boolean"),
			apiwrite.F("hetzner_ssh_key_ids", "nullable|array"), apiwrite.F("hetzner_ssh_key_ids.*", "integer"),
			apiwrite.F("hetzner_firewall_ids", "nullable|array"), apiwrite.F("hetzner_firewall_ids.*", "integer"),
			apiwrite.F("hetzner_network_ids", "nullable|array"), apiwrite.F("hetzner_network_ids.*", "integer"), scriptRule,
		),
		root: []string{"cloud_init_script", "hetzner_ssh_key_ids"}, rootReason: scriptNeedsDeploy, check: checkHetzner, create: createHetzner,
	},
	"digitalocean": {
		rules: serverRules(
			apiwrite.F("region", "required|string"), apiwrite.F("size", "required|string"), apiwrite.F("image", "required"), nameRule, keyRule,
			apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("monitoring", "nullable|boolean"),
			apiwrite.F("digitalocean_ssh_key_ids", "nullable|array"), apiwrite.F("digitalocean_ssh_key_ids.*", "integer"), scriptRule,
		),
		root: []string{"cloud_init_script", "digitalocean_ssh_key_ids"}, rootReason: scriptNeedsDeploy, create: createDroplet,
	},
	"vultr": {
		rules: serverRules(
			apiwrite.F("region", "required|string"), apiwrite.F("plan", "required|string"), apiwrite.F("os_id", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("disable_public_ipv4", "nullable|boolean"),
			apiwrite.F("vultr_ssh_key_ids", "nullable|array"), apiwrite.F("vultr_ssh_key_ids.*", "string"), scriptRule,
		),
		root: []string{"cloud_init_script", "vultr_ssh_key_ids"}, rootReason: scriptNeedsDeploy, check: checkVultr, create: createVultr,
	},
	"hostinger": {
		rules: serverRules(
			apiwrite.F("item_id", "required|string"), apiwrite.F("data_center_id", "required|integer"), apiwrite.F("template_id", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_backups", "nullable|boolean"), apiwrite.F("public_key_ids", "nullable|array"), apiwrite.F("public_key_ids.*", "integer"),
			apiwrite.F("post_install_script_id", "nullable|integer"),
		),
		root: []string{"public_key_ids"}, create: createHostinger,
		rootReason: "A post-install script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.",
	},
}

func (o *order) needsDeploy(reason string) error {
	if o.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. "+reason)
}

// orDefault sets a field that is null or missing.
func (o *order) orDefault(field string, value any) {
	if o.in.Get(field) == nil {
		o.in.Set(field, value)
	}
}

// CreateServer is POST /api/v1/servers/<provider>.
func CreateServer(provider string) apiwrite.Handler {
	k := kinds[provider]
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		// VultrController has no authorize('create'). Its token lookup denies a
		// member too, but only after the validation.
		if provider != "vultr" {
			if err := c.AuthorizeAdmin(""); err != nil {
				return nil, err
			}
		}
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		var allowed []string
		for _, rule := range k.rules {
			if !strings.Contains(rule.Name, "*") {
				allowed = append(allowed, rule.Name)
			}
		}
		if errs := in.Validate(apiwrite.APIMessages(nil), k.rules...).Extra(in, allowed...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		o := &order{Call: c, in: in, provider: provider}
		if provider == "hostinger" && in.Filled("post_install_script_id") || slices.ContainsFunc(k.root, func(field string) bool { return apiwrite.Bool(in.Get(field)) }) {
			if err := o.needsDeploy(k.rootReason); err != nil {
				return nil, err
			}
		}
		o.validate = c.P.HasAbility("deploy")
		if in.Filled("instant_validate") {
			o.validate = in.Boolean("instant_validate", false)
		}
		validation := func() error {
			if o.validate {
				return o.needsDeploy(validationNeedsDeploy)
			}
			return nil
		}
		// Only HostingerController checks the permission before the limit.
		if provider == "hostinger" {
			if err := validation(); err != nil {
				return nil, err
			}
		}
		reached, err := c.ServerLimitReached(c.P.TeamID)
		if err != nil {
			return nil, err
		}
		if reached {
			return nil, apiwrite.FailMessage(400, "Server limit reached for your subscription.")
		}
		if err := validation(); err != nil {
			return nil, err
		}
		if k.check != nil {
			if err := k.check(o); err != nil {
				return nil, err
			}
		}
		if err := o.lookUp(); err != nil {
			return nil, err
		}
		// From here the request must finish: the provider bills the new server.
		if err := c.Detach(); err != nil {
			return nil, err
		}
		c.SlowReply(slowReply)
		response, err := k.create(o)
		if err != nil {
			return o.failed(err)
		}
		return response, nil
	}
}

func (o *order) lookUp() (err error) {
	name := o.in.Text("name")
	if !apiwrite.Bool(name) {
		if name, err = apiwrite.RandomName(); err != nil {
			return err
		}
	}
	o.name = apiwrite.Lower(strings.Trim(name, " \t\n\r\x00\v"))
	if o.token, err = providerToken(o.Call, o.in, o.provider); err != nil {
		return err
	}
	o.key, err = o.Load("private_key", "team_id=$1 AND uuid=$2", o.P.TeamID, o.in.Text("private_key_uuid"))
	if err == nil && o.key == nil {
		err = apiwrite.NotFound("Private key")
	}
	return err
}

// failed gives the reply for an error of the order. The rows of the last
// transaction are gone.
func (o *order) failed(err error) (*apiwrite.Response, error) {
	if o.Tx == nil {
		return nil, err // The outcome of a commit is unknown.
	}
	if err := o.Restart(); err != nil {
		return nil, err
	}
	message := "Failed to create " + labels[o.provider] + " server."
	if errors.Is(err, errServerLimit) {
		return apiwrite.Message(400, "Server limit reached for your subscription.")
	}
	if limit, ok := errors.AsType[*cloudprovider.RateLimitError](err); ok {
		return rateLimited(limit)
	}
	if failure, ok := errors.AsType[*cloudprovider.APIError](err); ok {
		return providerFailure(failure, message)
	}
	if failure, ok := errors.AsType[*cloudprovider.CodeError](err); ok && failure.Code == 202 {
		return apiwrite.Message(202, failure.Message)
	}
	return apiwrite.Message(500, message)
}

func (o *order) apiToken() (string, error) {
	secret, ok := o.token.Get("token").(string)
	if !ok {
		return "", errToken
	}
	return secret, nil
}

func (o *order) publicKey() string { return apikeys.PublicKey(o.key.Text("private_key")) }

// attributes are the columns of the new server.
func (o *order) attributes(ip string, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"name", o.name, "ip", ip, "user", "root", "port", 22, "team_id", o.P.TeamID,
		"private_key_id", o.key.ID(), "cloud_provider_token_id", o.token.ID()}, more...)...)
}

// insert writes the rows of the server and commits them. saved is true when the
// server exists, or when nobody can tell because the commit had no reply.
func (o *order) insert(create func() (*apiwrite.Record, error)) (server *apiwrite.Record, saved bool, err error) {
	if server, err = create(); err != nil {
		return nil, false, err
	}
	if server == nil {
		return nil, false, errServerLimit
	}
	proxy := apiwrite.ServerProxy(server)
	proxy.Set("status", "exited")
	proxy.Set("type", "TRAEFIK")
	if err := server.Set("proxy", proxy); err != nil {
		return nil, false, err
	}
	if err := o.Save(server); err != nil {
		return nil, false, err
	}
	if o.page != nil && o.page.ScanImages {
		if err := scanImages(o.Unit, server); err != nil {
			return nil, false, err
		}
	}
	if err := o.Commit(); err != nil {
		found := true
		if failed := o.Effects.Writer.QueryRowContext(o.Ctx, "SELECT EXISTS(SELECT 1 FROM servers WHERE uuid=$1)", server.UUID()).Scan(&found); failed != nil {
			log.Printf("cannot tell whether the new %s server %s was saved", labels[o.provider], server.UUID())
			found = true
		}
		return nil, found, err
	}
	return server, true, nil
}

// track saves a server that the provider already bills. When no row can exist,
// it deletes the server at the provider, also after a panic.
func (o *order) track(id string, remove func(context.Context) error, attributes func() (*apiwrite.Map, error)) (server *apiwrite.Record, err error) {
	saved := false
	defer func() {
		if saved {
			return
		}
		if o.Tx != nil {
			_ = o.Restart() // Release the lock of the team before the slow request.
		}
		if failed := remove(o.Ctx); failed != nil {
			log.Printf("cannot delete the %s server %s that Coolify could not save", labels[o.provider], id)
		}
	}()
	server, saved, err = o.insert(func() (*apiwrite.Record, error) {
		values, err := attributes()
		if err != nil {
			return nil, err
		}
		return o.CreateServerWithinLimit(o.P.TeamID, values)
	})
	return server, err
}

// address saves the address that the provider gave later. PHP goes on when this
// fails, because the status check fills it in.
func (o *order) address(server *apiwrite.Record, ip, statusColumn string, status any) error {
	if status == nil {
		status = server.Get(statusColumn)
	}
	err := server.Fill(apiwrite.M("ip", ip, statusColumn, status))
	if err == nil {
		err = o.Save(server)
	}
	if err == nil {
		return o.Commit()
	}
	if err := o.Restart(); err != nil {
		return err
	}
	return o.Refresh(server)
}

// finish queues the validation, writes the audit event and replies.
func (o *order) finish(server *apiwrite.Record, event, idField string, id any, ip string, more ...any) (*apiwrite.Response, error) {
	if o.page != nil {
		return nil, o.page.finish(o, server)
	}
	if o.validate {
		o.Dispatch(handoff.Job{Class: `App\Jobs\ValidateNewCloudServerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	}
	if err := o.Audit(event, apiwrite.M("team_id", o.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), idField, id, "ip", ip)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M(append([]any{"uuid", server.UUID(), idField, id, "ip", ip}, more...)...))
}

func items(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}

func (o *order) userData(params *apiwrite.Map) *apiwrite.Map {
	if script := o.in.Get("cloud_init_script"); apiwrite.Bool(script) {
		params.Set("user_data", script)
	}
	return params
}

func checkHetzner(o *order) error {
	o.orDefault("enable_ipv4", true)
	o.orDefault("enable_ipv6", true)
	if o.in.Boolean("enable_ipv4", false) || o.in.Boolean("enable_ipv6", false) {
		return nil
	}
	errs := apiwrite.NewErrors()
	errs.Add("enable_ipv4", "Enable at least one public IP protocol.")
	errs.Add("enable_ipv6", "Enable at least one public IP protocol.")
	return apiwrite.Invalid(errs)
}

func createHetzner(o *order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewHetzner(o.HTTP, secret)
	keys, err := service.SSHKeys(o.Ctx)
	if err != nil {
		return nil, err
	}
	keyID := keyWithFingerprint(keys, apikeys.MD5Fingerprint(o.key.Text("private_key")))
	if keyID == nil {
		uploaded, err := service.UploadSSHKey(o.Ctx, o.key.Text("name"), o.publicKey())
		if err != nil {
			return nil, err
		}
		if keyID = uploaded.Get("id"); keyID == nil {
			return nil, errors.New("the uploaded key has no id")
		}
	}
	params := apiwrite.M("name", o.name, "server_type", o.in.Get("server_type"), "image", o.in.Get("image"), "location", o.in.Get("location"),
		"start_after_create", true, "ssh_keys", cloudprovider.Keys(keyID, items(o.in.Get("hetzner_ssh_key_ids"))),
		"public_net", apiwrite.M("enable_ipv4", o.in.Get("enable_ipv4"), "enable_ipv6", o.in.Get("enable_ipv6")))
	if ids := cloudprovider.Unique(items(o.in.Get("hetzner_firewall_ids"))); len(ids) > 0 {
		firewalls := make([]any, len(ids))
		for i, id := range ids {
			firewalls[i] = apiwrite.M("firewall", apiwrite.Int(id))
		}
		params.Set("firewalls", firewalls)
	}
	if ids := cloudprovider.Unique(items(o.in.Get("hetzner_network_ids"))); len(ids) > 0 {
		params.Set("networks", ids)
	}
	created, err := service.CreateServer(o.Ctx, o.userData(params))
	if err != nil {
		return nil, err
	}
	id, err := cloudprovider.ID(created)
	if err != nil {
		return nil, err
	}
	ip := ""
	server, err := o.track(strconv.FormatInt(id, 10), func(ctx context.Context) error { return service.DeleteServer(ctx, id) }, func() (*apiwrite.Map, error) {
		v4, v6 := cloudprovider.Get(created, "public_net.ipv4.ip"), cloudprovider.Get(created, "public_net.ipv6.ip")
		if apiwrite.Bool(o.in.Get("enable_ipv4")) && v4 != nil {
			ip = apiwrite.String(v4)
		} else if apiwrite.Bool(o.in.Get("enable_ipv6")) && v6 != nil {
			ip = cloudprovider.HetznerServerIPv6(apiwrite.String(v6))
		}
		if ip == "" && o.page == nil {
			return nil, errors.New("no public IP address available")
		}
		values := o.attributes(cmp.Or(ip, placeholderIP), "hetzner_server_id", created.Get("id"), "hetzner_server_status", created.Get("status"))
		if o.page != nil {
			values.Set("name", o.page.Name)
		}
		return values, nil
	})
	if err != nil {
		return nil, err
	}
	if apiwrite.Bool(o.in.Get("enable_backups")) {
		_ = service.EnableServerBackup(o.Ctx, id) // PHP only reports the error: the server works without backups.
	}
	return o.finish(server, "api.hetzner_server.created", "hetzner_server_id", created.Get("id"), ip)
}

func keyWithFingerprint(keys []any, fingerprint string) any {
	for _, key := range keys {
		if fingerprint != "" && cloudprovider.Get(key, "fingerprint") == fingerprint {
			return cloudprovider.Get(key, "id")
		}
	}
	return nil
}

func createDroplet(o *order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewDigitalOcean(o.HTTP, secret)
	keys, err := service.SSHKeys(o.Ctx)
	if err != nil {
		return nil, err
	}
	keyID := keyWithFingerprint(keys, apikeys.MD5Fingerprint(o.key.Text("private_key")))
	if keyID == nil {
		uploaded, err := service.UploadSSHKey(o.Ctx, o.key.Text("name"), o.publicKey())
		if err != nil {
			return nil, err
		}
		if keyID, err = cloudprovider.ID(uploaded); err != nil {
			return nil, err
		}
	}
	ipv6 := o.in.Boolean("enable_ipv6", true)
	droplet, err := service.CreateDroplet(o.Ctx, o.userData(apiwrite.M("name", o.name, "region", o.in.Get("region"), "size", o.in.Get("size"), "image", o.in.Get("image"),
		"ssh_keys", cloudprovider.Keys(apiwrite.Int(keyID), items(o.in.Get("digitalocean_ssh_key_ids"))), "ipv6", ipv6, "monitoring", o.in.Boolean("monitoring", true))))
	if err != nil {
		return nil, err
	}
	id, err := cloudprovider.ID(droplet)
	if err != nil {
		return nil, err
	}
	server, err := o.track(strconv.FormatInt(id, 10), func(ctx context.Context) error { return service.DeleteDroplet(ctx, id) }, func() (*apiwrite.Map, error) {
		return o.attributes(placeholderIP, "digitalocean_droplet_id", id, "digitalocean_droplet_status", droplet.Get("status")), nil
	})
	if err != nil {
		return nil, err
	}
	// The status check fills in the address when the provider needs longer.
	if ready, err := service.WaitForPublicIP(o.Ctx, droplet, true, ipv6); err == nil {
		if ip := cloudprovider.DropletIP(ready, true, ipv6); ip != "" {
			if err := o.address(server, ip, "digitalocean_droplet_status", ready.Get("status")); err != nil {
				return nil, err
			}
		}
	}
	return o.finish(server, "api.digitalocean_droplet.created", "digitalocean_droplet_id", id, apiwrite.ServerIP(server))
}

func checkVultr(o *order) error {
	o.orDefault("enable_ipv6", true)
	o.orDefault("disable_public_ipv4", false)
	if apiwrite.Bool(o.in.Get("disable_public_ipv4")) && !apiwrite.Bool(o.in.Get("enable_ipv6")) {
		return apiwrite.InvalidField("enable_ipv6", "Enable IPv6 when disabling public IPv4.")
	}
	return nil
}

// keyBody is the type and the data of a public key, without its comment.
func keyBody(public string) string {
	fields := strings.Fields(public)
	return strings.Join(fields[:min(2, len(fields))], " ")
}

func createVultr(o *order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewVultr(o.HTTP, secret)
	public := o.publicKey()
	keys, err := service.SSHKeys(o.Ctx)
	if err != nil {
		return nil, err
	}
	var keyID any
	if i := slices.IndexFunc(keys, func(key any) bool {
		return keyBody(apiwrite.String(cloudprovider.Get(key, "ssh_key"))) == keyBody(public)
	}); i >= 0 {
		keyID = cloudprovider.Get(keys[i], "id")
	} else {
		uploaded, err := service.UploadSSHKey(o.Ctx, o.key.Text("name"), public)
		if err != nil {
			return nil, err
		}
		keyID = uploaded.Get("id")
	}
	if keyID == nil {
		return nil, errors.New("the SSH key has no id")
	}
	disableIPv4, ipv6 := o.in.Get("disable_public_ipv4"), o.in.Get("enable_ipv6")
	instance, err := service.CreateInstance(o.Ctx, o.userData(apiwrite.M("region", o.in.Get("region"), "plan", o.in.Get("plan"), "os_id", o.in.Get("os_id"),
		"label", o.name, "hostname", o.name, "sshkey_id", cloudprovider.Keys(keyID, items(o.in.Get("vultr_ssh_key_ids"))),
		"enable_ipv6", ipv6, "disable_public_ipv4", disableIPv4)))
	if err != nil {
		return nil, err
	}
	if instance.Get("id") == nil {
		return nil, errors.New("the new instance has no id")
	}
	id := apiwrite.String(instance.Get("id"))
	server, err := o.track(id, func(ctx context.Context) error { return service.DeleteInstance(ctx, id) }, func() (*apiwrite.Map, error) {
		ip := cloudprovider.VultrIP(instance, apiwrite.Bool(disableIPv4), apiwrite.Bool(ipv6))
		if ip == "" {
			ip = placeholderIP
		}
		return o.attributes(ip, "vultr_instance_id", id, "vultr_instance_status", instance.Get("status")), nil
	})
	if err != nil {
		return nil, err
	}
	if ready, err := service.WaitForPublicIP(o.Ctx, instance, apiwrite.Bool(disableIPv4), apiwrite.Bool(ipv6)); err == nil {
		if ip := cloudprovider.VultrIP(ready, apiwrite.Bool(disableIPv4), apiwrite.Bool(ipv6)); ip != "" && ip != apiwrite.ServerIP(server) {
			if err := o.address(server, ip, "vultr_instance_status", ready.Get("status")); err != nil {
				return nil, err
			}
		}
	}
	return o.finish(server, "api.vultr_server.created", "vultr_instance_id", id, apiwrite.ServerIP(server))
}

func createHostinger(o *order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewHostinger(o.HTTP, secret)
	if o.page != nil {
		if err := o.offered(service); err != nil {
			return nil, err
		}
	}
	setup := apiwrite.M("data_center_id", apiwrite.Int(o.in.Get("data_center_id")), "template_id", apiwrite.Int(o.in.Get("template_id")), "hostname", o.name,
		"enable_backups", o.in.Boolean("enable_backups", false), "public_key", apiwrite.M("name", o.key.Text("name"), "key", o.publicKey()))
	if o.in.Filled("post_install_script_id") {
		setup.Set("post_install_script_id", apiwrite.Int(o.in.Get("post_install_script_id")))
	}
	machine, err := service.PurchaseVirtualMachine(o.Ctx, o.in.Text("item_id"), setup)
	if err != nil {
		return nil, err
	}
	id := apiwrite.Int(machine.Get("id"))
	// A VPS is paid in advance, so nothing deletes it: the reply names it.
	lost := func() (*apiwrite.Response, error) {
		log.Printf("the Hostinger VPS %d was purchased but not saved", id)
		return apiwrite.JSON(500, apiwrite.M("message", "The Hostinger VPS was purchased but could not be saved in Coolify. Manage it in hPanel.", "hostinger_virtual_machine_id", id))
	}
	server, _, err := o.insert(func() (*apiwrite.Record, error) {
		return o.Create("server", o.attributes(placeholderIP, "hostinger_virtual_machine_id", machine.Get("id"), "hostinger_virtual_machine_status", machine.Get("state")))
	})
	if err != nil {
		if o.Tx == nil {
			return nil, err
		}
		if err := o.Restart(); err != nil {
			return nil, err
		}
		if o.page != nil {
			return nil, &PurchaseNotSaved{id, err}
		}
		return lost()
	}
	attached := error(nil)
	if keys := items(o.in.Get("public_key_ids")); len(keys) > 0 {
		attached = service.AttachPublicKeys(o.Ctx, id, keys)
	}
	if attached == nil {
		if ready, err := service.WaitForPublicIP(o.Ctx, machine); err == nil {
			machine = ready
			if ip := cloudprovider.HostingerIP(machine); ip != "" {
				if err := o.address(server, ip, "hostinger_virtual_machine_status", machine.Get("state")); err != nil {
					return nil, err
				}
			}
		}
	}
	ip := apiwrite.ServerIP(server)
	return o.finish(server, "api.hostinger_virtual_machine.created", "hostinger_virtual_machine_id", machine.Get("id"), ip, "provisioning", ip == placeholderIP)
}

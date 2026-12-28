// Package cloudservers orders servers from the cloud providers for the API and the "New server" page.
package cloudservers

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/handoff"
	"app/internal/sshkeys"
	"app/models"
)

const (
	placeholderIP = "1.2.3.4" // Server::PLACEHOLDER_IP

	scriptNeedsDeploy = "A cloud-init script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission."
)

var ErrServerLimit = errors.New("server limit reached")

// Order is one request for a new server.
type Order struct {
	*apiwrite.Call
	In       apiwrite.Input
	Provider string
	Name     string // Lower case, for RFC 1123.
	Validate bool
	Token    *models.CloudProviderToken
	Key      *models.PrivateKey
	page     *Page // nil for the API
}

// kind holds what differs between the providers before the order.
type kind struct {
	Rules []apiwrite.FieldRules
	// Root are the fields that run code as root on the new server.
	Root       []string
	RootReason string
	// Check runs after the defaults and before the lookups.
	Check  func(o *Order) error
	Create func(o *Order) (*apiwrite.Response, error)
}

func serverRules(more ...apiwrite.FieldRules) []apiwrite.FieldRules {
	return slices.Concat(TokenRules, more, []apiwrite.FieldRules{apiwrite.F("instant_validate", "nullable|boolean")})
}

var (
	nameRule   = apiwrite.F("name", "nullable", "string", "max:253", apiwrite.RuleFunc(apiwrite.ValidHostname))
	keyRule    = apiwrite.F("private_key_uuid", "required|string")
	scriptRule = apiwrite.F("cloud_init_script", "nullable", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml))
)

var Kinds = map[string]kind{
	"hetzner": {
		Rules: serverRules(
			apiwrite.F("location", "required|string"), apiwrite.F("server_type", "required|string"), apiwrite.F("image", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_ipv4", "nullable|boolean"), apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("enable_backups", "nullable|boolean"),
			apiwrite.F("hetzner_ssh_key_ids", "nullable|array"), apiwrite.F("hetzner_ssh_key_ids.*", "integer"),
			apiwrite.F("hetzner_firewall_ids", "nullable|array"), apiwrite.F("hetzner_firewall_ids.*", "integer"),
			apiwrite.F("hetzner_network_ids", "nullable|array"), apiwrite.F("hetzner_network_ids.*", "integer"), scriptRule,
		),
		Root: []string{"cloud_init_script", "hetzner_ssh_key_ids"}, RootReason: scriptNeedsDeploy, Check: checkHetzner, Create: createHetzner,
	},
	"digitalocean": {
		Rules: serverRules(
			apiwrite.F("region", "required|string"), apiwrite.F("size", "required|string"), apiwrite.F("image", "required"), nameRule, keyRule,
			apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("monitoring", "nullable|boolean"),
			apiwrite.F("digitalocean_ssh_key_ids", "nullable|array"), apiwrite.F("digitalocean_ssh_key_ids.*", "integer"), scriptRule,
		),
		Root: []string{"cloud_init_script", "digitalocean_ssh_key_ids"}, RootReason: scriptNeedsDeploy, Create: createDroplet,
	},
	"vultr": {
		Rules: serverRules(
			apiwrite.F("region", "required|string"), apiwrite.F("plan", "required|string"), apiwrite.F("os_id", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_ipv6", "nullable|boolean"), apiwrite.F("disable_public_ipv4", "nullable|boolean"),
			apiwrite.F("vultr_ssh_key_ids", "nullable|array"), apiwrite.F("vultr_ssh_key_ids.*", "string"), scriptRule,
		),
		Root: []string{"cloud_init_script", "vultr_ssh_key_ids"}, RootReason: scriptNeedsDeploy, Check: checkVultr, Create: createVultr,
	},
	"hostinger": {
		Rules: serverRules(
			apiwrite.F("item_id", "required|string"), apiwrite.F("data_center_id", "required|integer"), apiwrite.F("template_id", "required|integer"), nameRule, keyRule,
			apiwrite.F("enable_backups", "nullable|boolean"), apiwrite.F("public_key_ids", "nullable|array"), apiwrite.F("public_key_ids.*", "integer"),
			apiwrite.F("post_install_script_id", "nullable|integer"),
		),
		Root: []string{"public_key_ids"}, Create: createHostinger,
		RootReason: "A post-install script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.",
	},
}

// orDefault sets a field that is null or missing.
func (o *Order) orDefault(field string, value any) {
	if o.In.Get(field) == nil {
		o.In.Set(field, value)
	}
}

func (o *Order) apiToken() (string, error) {
	secret, err := o.Token.Token.Open(o.Crypt)
	if err != nil {
		return "", ErrToken
	}
	return secret, nil
}

func (o *Order) privateKey() string { return o.Key.PrivateKey.Text(o.Crypt) }

func (o *Order) publicKey() string { return sshkeys.PublicKey(o.privateKey()) }

// attributes are the columns of the new server.
func (o *Order) attributes(ip string, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"name", o.Name, "ip", ip, "user", "root", "port", 22, "team_id", o.P.TeamID,
		"private_key_id", o.Key.ID, "cloud_provider_token_id", o.Token.ID}, more...)...)
}

// insert writes the rows of the server and commits them. saved is true when the
// server exists, or when nobody can tell because the commit had no reply.
func (o *Order) insert(create func() (*apiwrite.Record, error)) (server *apiwrite.Record, saved bool, err error) {
	if server, err = create(); err != nil {
		return nil, false, err
	}
	if server == nil {
		return nil, false, ErrServerLimit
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
		if err := scanImages(o.Unit, server.ID()); err != nil {
			return nil, false, err
		}
	}
	if err := o.Commit(); err != nil {
		found := true
		if failed := o.Effects.Writer.QueryRowContext(o.Ctx, "SELECT EXISTS(SELECT 1 FROM servers WHERE uuid=$1)", server.UUID()).Scan(&found); failed != nil {
			log.Printf("cannot tell whether the new %s server %s was saved", cloudprovider.Labels[o.Provider], server.UUID())
			found = true
		}
		return nil, found, err
	}
	return server, true, nil
}

// track saves a server that the provider already bills. When no row can exist,
// it deletes the server at the provider, also after a panic.
func (o *Order) track(id string, remove func(context.Context) error, attributes func() (*apiwrite.Map, error)) (server *apiwrite.Record, err error) {
	saved := false
	defer func() {
		if saved {
			return
		}
		if o.Tx != nil {
			_ = o.Restart() // Release the lock of the team before the slow request.
		}
		if failed := remove(o.Ctx); failed != nil {
			log.Printf("cannot delete the %s server %s that Coolify could not save", cloudprovider.Labels[o.Provider], id)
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
func (o *Order) address(server *apiwrite.Record, ip, statusColumn string, status any) error {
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
func (o *Order) finish(server *apiwrite.Record, event, idField string, id any, ip string, more ...any) (*apiwrite.Response, error) {
	if o.page != nil {
		return nil, o.page.finish(o, server)
	}
	if o.Validate {
		o.Dispatch(handoff.Job{Class: `App\Jobs\ValidateNewCloudServerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	}
	if err := o.Audit(event, apiwrite.M("team_id", o.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), idField, id, "ip", ip)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M(append([]any{"uuid", server.UUID(), idField, id, "ip", ip}, more...)...))
}

func (o *Order) userData(params *apiwrite.Map) *apiwrite.Map {
	if script := o.In.Get("cloud_init_script"); apiwrite.Bool(script) {
		params.Set("user_data", script)
	}
	return params
}

func checkHetzner(o *Order) error {
	o.orDefault("enable_ipv4", true)
	o.orDefault("enable_ipv6", true)
	if o.In.Boolean("enable_ipv4", false) || o.In.Boolean("enable_ipv6", false) {
		return nil
	}
	errs := apiwrite.NewErrors()
	errs.Add("enable_ipv4", "Enable at least one public IP protocol.")
	errs.Add("enable_ipv6", "Enable at least one public IP protocol.")
	return apiwrite.Invalid(errs)
}

func createHetzner(o *Order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewHetzner(o.HTTP, secret)
	keys, err := service.SSHKeys(o.Ctx)
	if err != nil {
		return nil, err
	}
	keyID := keyWithFingerprint(keys, sshkeys.MD5Fingerprint(o.privateKey()))
	if keyID == nil {
		uploaded, err := service.UploadSSHKey(o.Ctx, o.Key.Name, o.publicKey())
		if err != nil {
			return nil, err
		}
		if keyID = uploaded.Get("id"); keyID == nil {
			return nil, errors.New("the uploaded key has no id")
		}
	}
	params := apiwrite.M("name", o.Name, "server_type", o.In.Get("server_type"), "image", o.In.Get("image"), "location", o.In.Get("location"),
		"start_after_create", true, "ssh_keys", cloudprovider.Keys(keyID, cloudprovider.Items(o.In.Get("hetzner_ssh_key_ids"))),
		"public_net", apiwrite.M("enable_ipv4", o.In.Get("enable_ipv4"), "enable_ipv6", o.In.Get("enable_ipv6")))
	if ids := cloudprovider.Unique(cloudprovider.Items(o.In.Get("hetzner_firewall_ids"))); len(ids) > 0 {
		firewalls := make([]any, len(ids))
		for i, id := range ids {
			firewalls[i] = apiwrite.M("firewall", apiwrite.Int(id))
		}
		params.Set("firewalls", firewalls)
	}
	if ids := cloudprovider.Unique(cloudprovider.Items(o.In.Get("hetzner_network_ids"))); len(ids) > 0 {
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
		if apiwrite.Bool(o.In.Get("enable_ipv4")) && v4 != nil {
			ip = apiwrite.String(v4)
		} else if apiwrite.Bool(o.In.Get("enable_ipv6")) && v6 != nil {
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
	if apiwrite.Bool(o.In.Get("enable_backups")) {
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

func createDroplet(o *Order) (*apiwrite.Response, error) {
	secret, err := o.apiToken()
	if err != nil {
		return nil, err
	}
	service := cloudprovider.NewDigitalOcean(o.HTTP, secret)
	keys, err := service.SSHKeys(o.Ctx)
	if err != nil {
		return nil, err
	}
	keyID := keyWithFingerprint(keys, sshkeys.MD5Fingerprint(o.privateKey()))
	if keyID == nil {
		uploaded, err := service.UploadSSHKey(o.Ctx, o.Key.Name, o.publicKey())
		if err != nil {
			return nil, err
		}
		if keyID, err = cloudprovider.ID(uploaded); err != nil {
			return nil, err
		}
	}
	ipv6 := o.In.Boolean("enable_ipv6", true)
	droplet, err := service.CreateDroplet(o.Ctx, o.userData(apiwrite.M("name", o.Name, "region", o.In.Get("region"), "size", o.In.Get("size"), "image", o.In.Get("image"),
		"ssh_keys", cloudprovider.Keys(apiwrite.Int(keyID), cloudprovider.Items(o.In.Get("digitalocean_ssh_key_ids"))), "ipv6", ipv6, "monitoring", o.In.Boolean("monitoring", true))))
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

func checkVultr(o *Order) error {
	o.orDefault("enable_ipv6", true)
	o.orDefault("disable_public_ipv4", false)
	if apiwrite.Bool(o.In.Get("disable_public_ipv4")) && !apiwrite.Bool(o.In.Get("enable_ipv6")) {
		return apiwrite.InvalidField("enable_ipv6", "Enable IPv6 when disabling public IPv4.")
	}
	return nil
}

// keyBody is the type and the data of a public key, without its comment.
func keyBody(public string) string {
	fields := strings.Fields(public)
	return strings.Join(fields[:min(2, len(fields))], " ")
}

func createVultr(o *Order) (*apiwrite.Response, error) {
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
		uploaded, err := service.UploadSSHKey(o.Ctx, o.Key.Name, public)
		if err != nil {
			return nil, err
		}
		keyID = uploaded.Get("id")
	}
	if keyID == nil {
		return nil, errors.New("the SSH key has no id")
	}
	disableIPv4, ipv6 := o.In.Get("disable_public_ipv4"), o.In.Get("enable_ipv6")
	instance, err := service.CreateInstance(o.Ctx, o.userData(apiwrite.M("region", o.In.Get("region"), "plan", o.In.Get("plan"), "os_id", o.In.Get("os_id"),
		"label", o.Name, "hostname", o.Name, "sshkey_id", cloudprovider.Keys(keyID, cloudprovider.Items(o.In.Get("vultr_ssh_key_ids"))),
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

func createHostinger(o *Order) (*apiwrite.Response, error) {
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
	setup := apiwrite.M("data_center_id", apiwrite.Int(o.In.Get("data_center_id")), "template_id", apiwrite.Int(o.In.Get("template_id")), "hostname", o.Name,
		"enable_backups", o.In.Boolean("enable_backups", false), "public_key", apiwrite.M("name", o.Key.Name, "key", o.publicKey()))
	if o.In.Filled("post_install_script_id") {
		setup.Set("post_install_script_id", apiwrite.Int(o.In.Get("post_install_script_id")))
	}
	machine, err := service.PurchaseVirtualMachine(o.Ctx, o.In.Text("item_id"), setup)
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
	if keys := cloudprovider.Items(o.In.Get("public_key_ids")); len(keys) > 0 {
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

var TokenRules = []apiwrite.FieldRules{
	apiwrite.F("cloud_provider_token_uuid", "required_without:cloud_provider_token_id|string"),
	apiwrite.F("cloud_provider_token_id", "required_without:cloud_provider_token_uuid|string"),
}

var ErrToken = errors.New("cannot decrypt the cloud provider token")

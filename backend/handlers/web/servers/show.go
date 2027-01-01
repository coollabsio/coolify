package servers

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/htmlsegments"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

const minimumDocker = "24" // constants.docker.minimum_required_version

// cloudProvider has the texts and columns of LinkServerCloudProvider::PROVIDERS.
type cloudProvider struct {
	key, label, column, statusColumn, resource, idLabel, manualLabel, manualPlaceholder string
	// thing and notLinked are the words of RefreshServerProviderStatus.
	thing, notLinked string
	linked           string
}

// cloudProviders is in the order of the page.
var cloudProviders = []cloudProvider{
	{"hetzner", "Hetzner", "hetzner_server_id", "hetzner_server_status", "Hetzner server", "Hetzner Server ID", "Server ID", "12345678",
		"Server", "a Hetzner Cloud server", "Server successfully linked to Hetzner Cloud!"},
	{"digitalocean", "DigitalOcean", "digitalocean_droplet_id", "digitalocean_droplet_status", "DigitalOcean droplet", "DigitalOcean Droplet ID", "Droplet ID", "12345678",
		"Droplet", "a DigitalOcean droplet", "Server successfully linked to DigitalOcean!"},
	{"vultr", "Vultr", "vultr_instance_id", "vultr_instance_status", "Vultr instance", "Vultr Instance ID", "Instance ID", "6d4b…",
		"Instance", "a Vultr instance", "Server successfully linked to Vultr!"},
	{"hostinger", "Hostinger", "hostinger_virtual_machine_id", "hostinger_virtual_machine_status", "Hostinger virtual machine", "Hostinger Virtual Machine ID", "Virtual Machine ID", "17923",
		"VPS", "a Hostinger VPS", "Server successfully linked to Hostinger!"},
}

func providerByKey(key string) *cloudProvider {
	i := slices.IndexFunc(cloudProviders, func(p cloudProvider) bool { return p.key == key })
	if i < 0 {
		return nil
	}
	return &cloudProviders[i]
}

// linkedProvider is RefreshServerProviderStatus::provider().
func (s *Server) linkedProvider() *cloudProvider {
	for i, p := range cloudProviders {
		if apiwrite.Filled(s.Row.Get(p.column)) {
			return &cloudProviders[i]
		}
	}
	return nil
}

// hasCloudToken tells whether the cloud provider token of the server exists.
func (s *Server) hasCloudToken(c *webauth.Context) (bool, error) {
	id, linked := s.Row.Get("cloud_provider_token_id").(int64)
	if !linked {
		return false, nil
	}
	return models.Exists[models.CloudProviderToken](c, "id=$1", id)
}

// generalForm is UpdateServerGeneralSettings::values().
func (s *Server) generalForm() inertia.Props {
	return inertia.P("name", s.Text("name"), "description", s.Row.Get("description"), "ip", s.Text("ip"), "user", s.Text("user"), "port", s.Text("port"),
		"connectionTimeout", s.Number("connection_timeout"), "serverTimezone", s.Setting("server_timezone"), "wildcardDomain", s.Settings.Get("wildcard_domain"),
		"publicIpv4", s.Settings.Get("public_ipv4"), "publicIpv6", s.Settings.Get("public_ipv6"))
}

// Show is ServerShowController::show().
func Show(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	update, local := s.Admin(c), s.IsLocalhost()
	token, err := s.hasCloudToken(c)
	if err != nil {
		return nil, err
	}
	var provider any
	if p := s.linkedProvider(); p != nil {
		status := s.Row.Get(p.statusColumn)
		provider = inertia.P("name", p.label, "key", p.key, "status", status, "hasToken", token,
			"refreshOnLoad", token && (p.key == "vultr" || !apiwrite.Bool(status)))
	}
	var logs, transfer, lima any
	if html := s.Text("validation_logs"); html != "" && html != "0" {
		logs = htmlsegments.Of(html)
	}
	if s.IsTransferredAway() {
		details, _ := s.Metadata.Get("transfer").(*apiwrite.Map)
		target, at := details.Get("target_instance_url"), "the transfer"
		if !apiwrite.Bool(target) {
			target = "another Coolify instance"
		}
		if when := details.Get("transferred_at"); apiwrite.Bool(when) {
			parsed, _ := phptime.Parse(apiwrite.String(when))
			at = parsed.Format("Mon, Jan 2, 2006 3:04 PM") + " UTC"
		}
		transfer = inertia.P("target", target, "transferredAt", at)
	}
	if c.App.Env == "local" && slices.Contains([]string{"lima-ubuntu-2404", "lima-ubuntu-2604"}, s.UUID) {
		lima = "limactl start --yes --name=coolify-" + s.UUID + " docker/lima/" + s.UUID[len("lima-"):] + ".yaml"
	}
	details, gpus, toolkit := s.hardware()
	linkable := []inertia.Props{}
	if update && !local {
		if linkable, err = s.linkableProviders(c); err != nil {
			return nil, err
		}
	}
	var finish any
	if !local {
		if finish, err = transferFinish(c, s); err != nil {
			return nil, err
		}
	}
	zones := slices.Sorted(slices.Values(apiwrite.Timezones()))
	cloud := c.App.Write.Cloud
	show := func(route string) string { return c.Path("server.show."+route, "server_uuid", s.UUID) }
	page := func(route string) string { return c.Path(route, "server_uuid", s.UUID) }
	return Render(c, s, "server.show", "Server/Show", inertia.P(
		"title", phpvalue.Limit(s.Name, 24)+" | Server | Coolify", "canUpdate", update, "form", s.generalForm(), "serverRole", s.Role, "isSwarmWorker", s.SwarmWorker,
		"isValidating", apiwrite.Bool(s.Row.Get("is_validating")), "dockerMinimumVersion", minimumDocker, "timezones", zones,
		"server", inertia.P("uuid", s.UUID, "name", s.Name, "isLocalhost", local, "isFunctional", s.Functional(), "isTransferredAway", s.IsTransferredAway(),
			"canRestoreIp", update && !s.IsTransferredAway() && s.HasPlaceholderIP() && apiwrite.Filled(s.Row.Get("ip_previous")), "canBeValidated", !s.IsTransferredAway(), "forceDisabledCloud", s.Server.Settings.ForceDisabled && cloud,
			"canBeReEnabled", s.Server.Settings.ForceDisabled && !cloud && !s.IsTransferredAway(), "teamId", s.TeamID,
			"hostKeyPending", apiwrite.Filled(s.PendingHostKey.String), "hasMetadata", details != nil, "details", details, "gpus", gpus,
			"nvidiaContainerToolkit", toolkit, "validationLogs", logs, "transfer", transfer, "provider", provider, "limaStartCommand", lima),
		"transferFinish", finish, "linkableProviders", linkable,
		"urls", inertia.P("save", show("save"), "role", show("role"), "validate", show("validate"), "validationStep", show("validation-step"),
			"checkLocalhost", show("check-localhost"), "metadata", show("metadata"), "providerStatus", show("provider-status"), "powerOn", show("power-on"),
			"providerSearch", show("provider-search"), "providerLink", show("provider-link"), "enableManagement", show("enable-management"),
			"security", page("server.security")+"#server-host-key-section", "transfer", page("server.transfer"),
			"transferFinishRefresh", page("server.transfer-finish.refresh"), "activity", strings.TrimSuffix(c.Path("server.layout.status", "uuid", s.UUID), "/status")+"/activity"),
	))
}

// hardware gives the saved details of the server. They are null before the first check.
func (s *Server) hardware() (details, gpus any, toolkit bool) {
	saved := s.Metadata
	if saved == nil || saved.Len() == 0 {
		return nil, nil, false
	}
	text := func(value any) string {
		if value == nil {
			return "N/A"
		}
		return apiwrite.String(value)
	}
	memory := "N/A"
	if bytes := saved.Get("memory_bytes"); bytes != nil {
		memory = tenths(apiwrite.Float(bytes)/1073741824) + " GB"
	}
	storage := "N/A"
	if total, available := saved.Get("disk_total_bytes"), saved.Get("disk_available_bytes"); total != nil && available != nil {
		storage = phpvalue.FormatBytes(apiwrite.Float(available)) + " available of " + phpvalue.FormatBytes(apiwrite.Float(total))
	}
	runtime := "N/A"
	if value := saved.Get("container_runtime"); value != nil {
		runtime = phpvalue.UCFirst(apiwrite.String(value))
		if version := saved.Get("container_runtime_version"); version != nil {
			runtime += " " + apiwrite.String(version)
		}
	}
	row := func(label, value string) inertia.Props { return inertia.P("label", label, "value", value) }
	details = []inertia.Props{row("Hostname", text(saved.Get("hostname"))), row("Operating system", text(saved.Get("os"))), row("Architecture", text(saved.Get("arch"))), row("Kernel", text(saved.Get("kernel"))),
		row("CPU cores", text(saved.Get("cpus"))), row("Memory", memory), row("Storage", storage), row("Container runtime", runtime),
		row("Docker version", text(s.Settings.Get("docker_version"))), row("Compose version", text(s.Settings.Get("compose_version"))),
		row("Sentinel version", text(saved.Get("sentinel_version"))), row("Up since", text(saved.Get("uptime_since")))}
	toolkit = apiwrite.Bool(saved.Get("nvidia_container_toolkit"))
	found, checked := saved.Get("gpus").([]any)
	if !checked {
		return details, inertia.P("list", nil), toolkit
	}
	if len(found) == 0 {
		return details, nil, toolkit
	}
	list := []inertia.Props{}
	for _, value := range found {
		gpu, _ := value.(*apiwrite.Map)
		if gpu == nil {
			gpu = apiwrite.M()
		}
		or := func(key string) any { return cmp.Or(gpu.Get(key), any("")) }
		list = append(list, inertia.P("index", gpu.Get("index"), "name", or("name"), "memoryGb", rounded(apiwrite.Float(gpu.Get("memory_mb"))/1024), "uuid", or("uuid")))
	}
	return details, inertia.P("list", list), toolkit
}

func rounded(value float64) float64 { return phpvalue.Round(value, 1) }

func tenths(value float64) string { return strconv.FormatFloat(rounded(value), 'f', -1, 64) }

// linkableProviders is LinkServerCloudProvider::linkable().
func (s *Server) linkableProviders(c *webauth.Context) ([]inertia.Props, error) {
	list, err := models.ListOwned[models.CloudProviderToken](c, s.TeamID, "", "true")
	if err != nil {
		return nil, err
	}
	tokens := map[string][]inertia.Props{}
	for _, token := range list {
		tokens[token.Provider] = append(tokens[token.Provider], inertia.P("value", token.ID, "label", token.Name))
	}
	out := []inertia.Props{}
	for _, p := range cloudProviders {
		if !apiwrite.Bool(s.Row.Get(p.column)) && len(tokens[p.key]) > 0 {
			out = append(out, inertia.P("provider", p.key, "label", p.label, "manualLabel", p.manualLabel, "manualPlaceholder", p.manualPlaceholder, "tokens", tokens[p.key]))
		}
	}
	return out, nil
}

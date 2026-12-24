package proxy

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/remote"
)

const (
	maxSize     = 5 * 1024 * 1024
	maxVersions = 20
	tooLarge    = "__COOLIFY_PROXY_CONFIG_TOO_LARGE__"
	userLogs    = "traffic_analytics_user_accesslog_commands"
)

// Configuration is GetProxyConfiguration: the saved Compose file, the file on the server, or a new default file.
func (p *Proxy) Configuration() (string, error) {
	kind := p.kind()
	if kind == "NONE" {
		return "OK", nil
	}
	configuration := p.text("last_saved_proxy_configuration")
	if !empty(configuration) && !matchesType(kind, configuration) {
		configuration = ""
	}
	var err error
	if empty(configuration) {
		if configuration, err = p.backfill(); err != nil {
			return "", err
		}
	}
	if empty(configuration) {
		if configuration, err = p.generate(); err != nil {
			return "", err
		}
		configuration = php.StrTrim(configuration)
	} else if changed, err := p.removeDashboardLabels(); err != nil {
		return "", err
	} else if changed {
		configuration = p.text("last_saved_proxy_configuration")
	}
	return p.checkDashboard(configuration)
}

// Default is GetProxyConfiguration with forceRegenerate: a new default file. The caller saves it.
func (p *Proxy) Default() (string, error) {
	if p.kind() == "NONE" {
		return "OK", nil
	}
	configuration, err := p.generate()
	if err != nil {
		return "", err
	}
	return p.checkDashboard(php.StrTrim(configuration))
}

// checkDashboard remembers whether the file opens the dashboard of Traefik.
func (p *Proxy) checkDashboard(configuration string) (string, error) {
	if configuration == "" || configuration == "0" {
		return "", errNoConfiguration
	}
	available := "0"
	if strings.Contains(configuration, "--api.dashboard=true") && strings.Contains(configuration, "--api.insecure=true") {
		available = "1"
	}
	cache, err := p.U.Cache()
	if err != nil {
		return "", err
	}
	return configuration, cache.Put(p.U.Ctx, dashboardKey(p.Server.ID()), available, 0)
}

func matchesType(kind, configuration string) bool {
	document, err := yaml.Parse(configuration, yaml.DefaultMaxAliases)
	if err != nil || kind != Traefik && kind != Caddy && kind != "NGINX" {
		return true
	}
	return get(document, "services", strings.ToLower(kind)) != nil
}

// backfill reads the file of a server from before the file was stored in the database.
func (p *Proxy) backfill() (string, error) {
	path := p.path()
	file := remote.Quote(path + "/docker-compose.yml")
	output, err := p.run(true,
		"mkdir -p "+path,
		"if [ -f "+file+" ]; then",
		fmt.Sprintf(`    if [ "$(stat -c %%s %s)" -gt %d ]; then`, file, maxSize),
		"        echo '"+tooLarge+"'",
		"    else",
		fmt.Sprintf("        head -c %d %s", maxSize+1, file),
		"    fi",
		"fi",
	)
	if err != nil {
		return "", err
	}
	if output.Text == tooLarge || len(output.Text) > maxSize {
		return "", Refusal("Proxy configuration exceeds the 5 MiB size limit.")
	}
	if empty(output.Text) {
		return "", nil
	}
	if err := CheckPorts(output.Text); err != nil {
		return "", err
	}
	return output.Text, p.save("last_saved_proxy_configuration", output.Text)
}

// InvalidContainerName is the ValidationException of SaveProxyConfiguration::ensureDefaultContainerName().
type InvalidContainerName struct{ Service string }

func (e *InvalidContainerName) Error() string {
	return "The " + e.Service + " container_name must be coolify-proxy. Coolify uses this name to manage the proxy."
}

// Check validates a file as SaveProxyConfiguration does before it changes anything.
func (p *Proxy) Check(configuration string) error {
	if err := CheckPorts(configuration); err != nil || p.State.IsSwarm() {
		return err
	}
	document, err := yaml.ParseWith(configuration, yaml.ParseOptions{Tags: true})
	if err != nil {
		return err
	}
	services, _ := get(document, "services").(*php.Array)
	for _, service := range []string{"traefik", "caddy"} {
		if services == nil || !services.Has(service) {
			continue
		}
		name := get(services, service, "container_name")
		if tagged, ok := name.(yaml.Tagged); ok {
			name = tagged.Value
		}
		if name != container {
			return &InvalidContainerName{service}
		}
	}
	return nil
}

var savedHash = regexp.MustCompile(`\A[0-9a-f]{8}`)

// Save is SaveProxyConfiguration. It keeps the previous file in the history and in a backup on the server.
func (p *Proxy) Save(configuration, source string) error {
	if err := p.Check(configuration); err != nil {
		return err
	}
	hash := Hash(configuration)
	previousHash, _ := p.get("last_saved_settings").(string)
	previous, _ := p.get("last_saved_proxy_configuration").(string)
	if err := p.save("last_saved_settings", hash, "last_saved_proxy_configuration", configuration); err != nil {
		return err
	}
	if err := p.record(configuration, hash, source, previous); err != nil {
		return err
	}
	path := p.path()
	commands := []string{"mkdir -p " + path}
	// The hash goes into shell commands, so only a hash that Coolify wrote is used.
	if savedHash.MatchString(previousHash) && previousHash != hash {
		short, backups := previousHash[:8], path+"/backups"
		commands = append(commands,
			"mkdir -p "+backups,
			fmt.Sprintf(`if [ -z "$(find %s -maxdepth 1 -name 'docker-compose.*.%s.yml')" ]; then`, backups, short),
			fmt.Sprintf("    cp -f %s/docker-compose.yml %s/docker-compose.%s.%s.yml 2>/dev/null || true", path, backups, p.U.Now().Format("2006-01-02_15-04-05"), short),
			"fi",
			"find "+backups+" -maxdepth 1 -name 'docker-compose.*.yml' | sort -r | tail -n +11 | xargs -r rm -f",
		)
	}
	_, err := p.run(false, append(commands, "echo '"+encode(configuration)+"' | base64 -d | tee "+path+"/docker-compose.yml > /dev/null")...)
	return err
}

// record saves a version when the file differs from the newest version. The first version of a server starts from the
// file that was saved before the history existed.
func (p *Proxy) record(configuration, hash, source, previous string) error {
	const kind = "proxy_configuration_version"
	id := p.Server.ID()
	newest, err := p.U.List(kind, "id DESC", "server_id=$1", id)
	if err != nil || len(newest) > 0 && newest[0].Text("hash") == hash {
		return err
	}
	if old := Hash(previous); len(newest) == 0 && !apiwrite.Blank(previous) && old != hash {
		var applied any
		if p.get("last_applied_settings") == old {
			applied = p.U.Now()
		}
		if _, err := p.U.Create(kind, apiwrite.M("server_id", id, "configuration", previous, "hash", old, "source", "system", "applied_at", applied)); err != nil {
			return err
		}
	}
	var user any
	if principal := p.U.Principal(); principal != nil {
		user = principal.UserID
	}
	if _, err := p.U.Create(kind, apiwrite.M("server_id", id, "configuration", configuration, "hash", hash, "source", source, "user_id", user)); err != nil {
		return err
	}
	_, err = p.U.Tx.ExecContext(p.U.Ctx, `DELETE FROM proxy_configuration_versions WHERE server_id=$1
 AND id NOT IN (SELECT id FROM proxy_configuration_versions WHERE server_id=$1 ORDER BY id DESC LIMIT $2)
 AND id NOT IN (SELECT id FROM (SELECT id FROM proxy_configuration_versions WHERE server_id=$1 AND applied_at IS NOT NULL ORDER BY applied_at DESC, id DESC LIMIT 1) applied)`, id, maxVersions)
	return err
}

func (p *Proxy) destinationNetworks() ([]string, error) {
	table := "standalone_dockers"
	if p.State.IsSwarm() {
		table = "swarm_dockers"
	}
	return p.strings(`SELECT network FROM ` + table + ` WHERE server_id=$1 ORDER BY id`)
}

// strings reads one text column of a query about the server.
func (p *Proxy) strings(query string) (list []string, err error) {
	rows, err := p.U.Tx.QueryContext(p.U.Ctx, query, p.Server.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if !slices.Contains(list, text) {
			list = append(list, text)
		}
	}
	return list, rows.Err()
}

// generate is generateDefaultProxyConfiguration() without the extra flags of a development instance.
func (p *Proxy) generate() (string, error) {
	swarm, path := p.State.IsSwarm(), p.path()
	networks, err := p.destinationNetworks()
	if err != nil {
		return "", err
	}
	if len(networks) == 0 {
		networks = []string{"coolify"}
		if swarm {
			networks[0] = "coolify-overlay"
		}
	}
	external, names := php.NewArray(), php.NewArray()
	for _, network := range networks {
		if !predefined(network) {
			external.Set(network, php.Map("external", true))
			names.Append(network)
		}
	}
	var analytics bool
	if err := p.U.Tx.QueryRowContext(p.U.Ctx, `SELECT coalesce(is_traffic_analytics_enabled, false) FROM server_settings WHERE server_id=$1 ORDER BY id LIMIT 1`, p.Server.ID()).Scan(&analytics); err != nil {
		return "", err
	}
	var config *php.Array
	switch p.kind() {
	case Traefik:
		commands, err := p.accessLog(traefikCommands(swarm), analytics)
		if err != nil {
			return "", err
		}
		config = php.Map("name", container, "networks", external, "services", php.Map("traefik", traefikService(swarm, path, names, commands)))
		if analytics && !swarm {
			config.Array("services").Set("traefik-logrotate", php.Map(
				"container_name", rotationContainer, "image", "alpine:3.24", "restart", restartMode, "network_mode", "none",
				"volumes", php.Strings(path+":/traefik"), "labels", php.Strings("coolify.managed=true"),
				// Docker Compose interpolates `$VAR`, so every `$` is escaped as `$$`.
				"entrypoint", php.Strings("/bin/sh", "-c", strings.ReplaceAll(rotationScript, "$", "$$")),
			))
		}
	case Caddy:
		service := caddyService(path, names)
		if analytics {
			service.Array("volumes").Append(path + ":/traffic")
		}
		config = php.Map("networks", external, "services", php.Map("caddy", service))
	default:
		return "", nil
	}
	text := yaml.Dump(config, yaml.Options{Inline: 12, Indent: 2})
	return text, p.Save(text, "system")
}

func traefikCommands(swarm bool) []string {
	commands := []string{
		"--ping=true",
		"--ping.entrypoint=http",
		"--api.dashboard=true",
		"--entrypoints.http.address=:80",
		"--entrypoints.https.address=:443",
		"--entrypoints.http.http.encodequerysemicolons=true",
		"--entryPoints.http.http2.maxConcurrentStreams=250",
		"--entrypoints.https.http.encodequerysemicolons=true",
		"--entryPoints.https.http2.maxConcurrentStreams=250",
		"--entrypoints.https.http3",
		"--providers.file.directory=/traefik/dynamic/",
		"--providers.file.watch=true",
		"--certificatesresolvers.letsencrypt.acme.httpchallenge=true",
		"--certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=http",
		"--certificatesresolvers.letsencrypt.acme.storage=/traefik/acme.json",
		"--certificatesresolvers.letsencrypt.acme.keytype=EC384",
		"--api.insecure=false",
	}
	if swarm {
		return append(commands, "--providers.swarm.endpoint=unix:///var/run/docker.sock", "--providers.swarm.exposedbydefault=false")
	}
	return append(commands, "--providers.docker=true", "--providers.docker.exposedbydefault=false")
}

var accessLogCommands = []string{
	"--accesslog=true",
	"--accesslog.filepath=/traefik/access.log",
	"--accesslog.format=json",
	"--accesslog.fields.headers.names.Cf-Connecting-Ip=keep",
	"--accesslog.fields.headers.names.Cf-Ipcountry=keep",
	"--accesslog.fields.headers.names.Cf-Cache-Status=keep",
	"--accesslog.fields.headers.names.Cf-Verified-Bot=keep",
	"--accesslog.fields.headers.names.Cf-Ray=keep",
	"--accesslog.fields.headers.names.X-Forwarded-For=keep",
	"--accesslog.fields.headers.names.User-Agent=keep",
	"--accesslog.fields.headers.names.Referer=keep",
}

// accessLog is applyTraefikAccessLogCommands() for default commands, which have no access log flags. It remembers that
// Coolify added its flags, or gives back the flags of the user when traffic analytics is off.
func (p *Proxy) accessLog(commands []string, enabled bool) ([]string, error) {
	stored := p.get(userLogs)
	var user []string
	switch list := stored.(type) {
	case []any:
		for _, item := range list {
			user = append(user, apiwrite.String(item))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			user = append(user, apiwrite.String(list.Get(key)))
		}
	default:
		stored = nil
	}
	if enabled {
		commands = append(commands, accessLogCommands...)
		if _, isList := stored.([]any); isList {
			return commands, nil
		}
		return commands, p.save(userLogs, append([]string{}, user...))
	}
	if stored == nil {
		return commands, nil
	}
	for _, command := range user {
		if !slices.Contains(commands, command) {
			commands = append(commands, command)
		}
	}
	attributes := apiwrite.ServerProxy(p.Server)
	attributes.Delete(userLogs)
	if err := p.Server.Set("proxy", attributes); err != nil {
		return nil, err
	}
	return commands, p.U.Save(p.Server)
}

func traefikService(swarm bool, path string, networks *php.Array, commands []string) *php.Array {
	labels := php.Strings("traefik.enable=false", "coolify.managed=true", "coolify.proxy=true")
	service := php.NewArray()
	if !swarm {
		service = php.Map("container_name", container)
	}
	service.Set("image", "traefik:v3.8")
	if !swarm {
		service.Set("restart", restartMode)
	}
	service.Set("extra_hosts", php.Strings("host.docker.internal:host-gateway"))
	service.Set("networks", networks)
	service.Set("ports", php.Strings("80:80", "443:443", "443:443/udp", "8080:8080"))
	service.Set("healthcheck", php.Map("test", "wget -qO- http://localhost:80/ping || exit 1", "interval", "4s", "timeout", "2s", "retries", 5))
	service.Set("volumes", php.Strings("/var/run/docker.sock:/var/run/docker.sock:ro", path+":/traefik"))
	service.Set("command", php.Strings(commands...))
	if swarm {
		service.Set("deploy", php.Map("labels", labels, "placement", php.Map("constraints", php.Strings("node.role==manager"))))
	} else {
		service.Set("labels", labels)
	}
	return service
}

func caddyService(path string, networks *php.Array) *php.Array {
	return php.Map(
		"container_name", container,
		"image", "lucaslorentz/caddy-docker-proxy:2.13-alpine",
		"restart", restartMode,
		"extra_hosts", php.Strings("host.docker.internal:host-gateway"),
		"environment", php.Strings("CADDY_DOCKER_POLLING_INTERVAL=5s", "CADDY_DOCKER_CADDYFILE_PATH=/dynamic/Caddyfile"),
		"networks", networks,
		"ports", php.Strings("80:80", "443:443", "443:443/udp"),
		"labels", php.Strings("coolify.managed=true", "coolify.proxy=true", "caddy.key_type=p384"),
		"volumes", php.Strings("/var/run/docker.sock:/var/run/docker.sock:ro", path+"/dynamic:/dynamic", path+"/config:/config", path+"/data:/data"),
	)
}

const rotationScript = `log="${TRAEFIK_ACCESS_LOG:-/traefik/access.log}"
max_bytes="${TRAEFIK_ACCESS_LOG_MAX_BYTES:-20971520}"
interval="${TRAEFIK_ACCESS_LOG_ROTATE_INTERVAL:-60}"
keep=5
while true; do
  size=$(stat -c %s "$log" 2>/dev/null || echo 0)
  if [ "$size" -gt "$max_bytes" ]; then
    rm -f "$log.$keep.gz"
    i=$((keep - 1))
    while [ "$i" -ge 1 ]; do
      if [ -f "$log.$i.gz" ]; then mv -f "$log.$i.gz" "$log.$((i + 1)).gz"; fi
      i=$((i - 1))
    done
    if cp "$log" "$log.1"; then
      : > "$log"
      gzip -f "$log.1"
    fi
  fi
  sleep "$interval"
done`

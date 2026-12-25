package proxy

import (
	"encoding/json"
	"slices"
	"strings"

	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/live"
	"app/internal/metadata"
	"app/internal/remote"
	"app/internal/stopping"
)

// CheckStart returns live.ErrRunInPHP for a development instance, whose Traefik has other flags and paths. Call it
// before any change.
func (p *Proxy) CheckStart() error {
	if dockerconf.Dev() {
		return live.ErrRunInPHP
	}
	return nil
}

const (
	onServer = `((a.destination_type='App\Models\StandaloneDocker' AND a.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1))
 OR (a.destination_type='App\Models\SwarmDocker' AND a.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1)))`
	additional = `a.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)`
)

// StartCommands is StartProxy::startCommands(). They remove the old container only after the image pull.
func (p *Proxy) StartCommands() ([]string, error) {
	path := p.path()
	file := strings.TrimRight(path, "/") + "/docker-compose.yml"
	commands := []string{"mkdir -p " + path + "/dynamic"}
	if p.State.SwarmManager {
		return append(commands,
			"echo 'Creating required Docker Compose file.'",
			"echo 'Starting coolify-proxy.'",
			"docker stack deploy --detach=true -c "+file+" coolify-proxy",
			"echo 'Successfully started coolify-proxy.'",
		), nil
	}
	server, err := stopping.LoadServer(p.U.Ctx, p.U.DB, p.Server.ID(), true)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, remote.ErrServerNotFound
	}
	maintained, err := maintainedResources(p.U.Ctx, p.U.Tx, p.Server.ID())
	if err != nil {
		return nil, err
	}
	commands = append(commands,
		"echo '"+encode(caddyMaintenance(maintained))+"' | base64 -d | tee "+path+"/dynamic/Caddyfile > /dev/null",
		"echo 'Creating required Docker Compose file.'",
		"echo 'Pulling docker image.'",
		dockerconf.DockerConfigPrefix(p.State.Server)+"docker compose -f "+file+" pull",
		`if docker ps -a --format "{{.Names}}" | grep -q "^coolify-proxy$"; then`,
		"    echo 'Stopping and removing existing coolify-proxy.'",
		"    "+stopping.StopCommand(30, container, server.DockerVersion)+noFailure,
		"    docker rm -f coolify-proxy"+noFailure,
		"    # Wait for container to be fully removed",
		"    for i in {1..10}; do",
		`        if ! docker ps -a --format "{{.Names}}" | grep -q "^coolify-proxy$"; then`,
		"            break",
		"        fi",
		`        echo "Waiting for coolify-proxy to be removed... ($i/10)"`,
		"        sleep 1",
		"    done",
		"    echo 'Successfully stopped and removed existing coolify-proxy.'",
		"fi",
	)
	if p.kind() != Traefik {
		// The sidecar belongs to the Compose project of Traefik, so --remove-orphans of another proxy keeps it.
		commands = append(commands, "docker rm -f "+rotationContainer+noFailure)
	}
	networks, running, err := p.networks()
	if err != nil {
		return nil, err
	}
	commands = append(commands, p.ensureCommands(networks)...)
	commands = append(commands,
		"echo 'Starting coolify-proxy.'",
		"docker compose -f "+file+" up -d --wait --remove-orphans",
		"echo 'Successfully started coolify-proxy.'",
	)
	if !p.State.IsSwarm() {
		return append(commands, connectNetworks...), nil
	}
	for _, network := range running {
		commands = append(commands, overlayCommand(network)+" >/dev/null", remote.NetworkConnectCommand(network),
			"echo 'Successfully connected coolify-proxy to "+remote.Quote(network)+" network.'")
	}
	return commands, nil
}

// ensureCommands is ensureProxyNetworksExist().
func (p *Proxy) ensureCommands(networks []string) (commands []string) {
	for _, network := range networks {
		create := remote.NetworkEnsureCommand(network)
		if p.State.IsSwarm() {
			create = overlayCommand(network)
		}
		commands = append(commands, "echo 'Ensuring network "+remote.Quote(network)+" exists...'", create)
	}
	return commands
}

func overlayCommand(network string) string {
	name := remote.Quote(network)
	return "docker network inspect " + name + " >/dev/null 2>&1 || docker network create --driver overlay --attachable " + name
}

// connectNetworks connects coolify-proxy to every network of the containers of Coolify, except the networks with the
// label coolify.proxy.connect=false.
var connectNetworks = []string{
	`for network in $(docker inspect $(docker ps -a --filter label=coolify.managed=true --format "{{.ID}}") --format='{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' 2>/dev/null | sort -u); do`,
	`    if [ -z "$network" ] || [ "$network" = "bridge" ] || [ "$network" = "host" ] || [ "$network" = "none" ] || [ "$network" = "default" ]; then`,
	"        continue",
	"    fi",
	`    case "$(docker network inspect --format 'connect={{index .Labels "coolify.proxy.connect"}}' "$network" 2>/dev/null)" in connect=false) continue ;; connect=*) ;; *) continue ;; esac`,
	`    docker network connect --gw-priority -1 "$network" coolify-proxy >/dev/null 2>&1 || docker network connect "$network" coolify-proxy >/dev/null 2>&1 || true`,
	"done",
}

func predefined(network string) bool { return network == "default" || network == "host" }
func usable(network string) bool {
	return !predefined(network) && dockerNetwork.MatchString(network)
}

// networks is collectDockerNetworksByServer(): the networks of the destinations and of the resources, and the ones of
// them whose resources run.
func (p *Proxy) networks() (all, running []string, err error) {
	add := func(list *[]string, names ...string) {
		for _, name := range names {
			if usable(name) && !slices.Contains(*list, name) {
				*list = append(*list, name)
			}
		}
	}
	destinations, err := p.destinationNetworks()
	if err != nil {
		return nil, nil, err
	}
	add(&all, destinations...)
	add(&running, destinations...)
	err = p.resourceNetworks(func(runs bool, names ...string) {
		add(&all, names...)
		if runs {
			add(&running, names...)
		}
	})
	if err == nil && len(running) == 0 {
		all = []string{"coolify"}
		if p.State.IsSwarm() {
			all[0] = "coolify-overlay"
		}
		running = all
	}
	return all, running, err
}

// resourceNetworks gives the networks of the services, the Compose applications and their running previews, with the
// state of the resource.
func (p *Proxy) resourceNetworks(add func(running bool, names ...string)) error {
	type resource struct{ uuid, text, states string }
	list := func(query string) (out []resource, err error) {
		rows, err := p.U.Tx.QueryContext(p.U.Ctx, query, p.Server.ID())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var r resource
			if err := rows.Scan(&r.uuid, &r.text, &r.states); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rows.Err()
	}
	services, err := list(`SELECT uuid, coalesce(docker_compose_raw, ''), (SELECT coalesce(json_agg(CASE WHEN exclude_from_status THEN status || ':excluded' ELSE status END), '[]') FROM (
 SELECT status, exclude_from_status FROM service_applications WHERE service_id=s.id AND deleted_at IS NULL AND NOT is_removed_from_compose
 UNION ALL SELECT status, exclude_from_status FROM service_databases WHERE service_id=s.id AND deleted_at IS NULL AND NOT is_removed_from_compose) parts)
 FROM services s WHERE server_id=$1 AND deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	for _, s := range services {
		starting, err := databaseops.LatestRunning(p.U, s.uuid)
		if err != nil {
			return err
		}
		add(!starting && strings.Contains(metadata.ServiceStatus(states(s.states)), "running"), serviceNetworks(s.uuid, s.text)...)
	}
	const replicas = `(SELECT coalesce(json_agg(d.status), '[]') FROM additional_destinations d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.application_id=a.id)`
	for _, place := range []string{onServer, additional} {
		applications, err := list(`SELECT a.uuid, coalesce(a.status, ''), ` + replicas + ` FROM applications a WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND ` + place + ` ORDER BY a.id`)
		if err != nil {
			return err
		}
		for _, a := range applications {
			add(strings.HasPrefix(metadata.DestinationStatus(a.text, states(a.states)), "running"), a.uuid)
		}
	}
	previews, err := p.strings(`SELECT a.uuid || '-' || v.pull_request_id FROM applications a JOIN application_previews v ON v.application_id=a.id
 WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND v.deleted_at IS NULL AND v.status LIKE 'running%' AND ` + onServer + `
 ORDER BY a.destination_type, a.destination_id, a.id, v.id`)
	add(true, previews...)
	return err
}

func states(list string) (out []string) {
	_ = json.Unmarshal([]byte(list), &out)
	return out
}

// serviceNetworks is Service::proxyNetworks(): the network of the stack and the external networks.
func serviceNetworks(uuid, source string) []string {
	if !compose.HasNetworks(source) {
		return nil
	}
	out := []string{uuid}
	document, _ := compose.ParseDocument(source)
	networks, _ := get(document, "networks").(*php.Array)
	for _, key := range networks.Keys() {
		network, _ := networks.Get(key).(*php.Array)
		if network == nil || !external(network.Get("external")) {
			continue
		}
		name := key
		if network.Has("name") {
			name = network.Get("name")
		}
		out = append(out, php.String(name))
	}
	return out
}

// external is FILTER_VALIDATE_BOOLEAN.
func external(value any) bool {
	return !php.IsArray(value) && slices.Contains([]string{"1", "true", "on", "yes"}, php.Lower(php.StrTrim(php.String(value))))
}

// UnusedNetworks are the networks of resources on this server that do not run.
func (p *Proxy) UnusedNetworks() ([]string, error) {
	all, running, err := p.networks()
	return slices.DeleteFunc(all, func(network string) bool { return slices.Contains(running, network) }), err
}

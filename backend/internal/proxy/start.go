package proxy

import (
	"slices"
	"strings"

	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

// CheckStart returns live.ErrRunInPHP for a server whose start needs a part that is not ported: a page for a resource
// in maintenance mode, a swarm worker without a manager role, a server whose only networks depend on the state of its
// resources, and a development instance. Call it before any change.
func (p *Proxy) CheckStart() error {
	kind := p.kind()
	if kind == "" || dockerconf.Dev() || p.State.SwarmWorker && !p.State.SwarmManager {
		return live.ErrRunInPHP
	}
	if p.State.SwarmManager {
		return nil
	}
	if kind == Traefik || kind == Caddy {
		if maintained, err := p.inMaintenance(); err != nil {
			return err
		} else if maintained {
			return live.ErrRunInPHP
		}
	}
	destinations, err := p.destinationNetworks()
	if err != nil || slices.ContainsFunc(destinations, usable) {
		return err
	}
	resources, err := p.resourceNetworks()
	if err == nil && len(resources) > 0 {
		return live.ErrRunInPHP
	}
	return err
}

const (
	onServer = `((a.destination_type='App\Models\StandaloneDocker' AND a.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1))
 OR (a.destination_type='App\Models\SwarmDocker' AND a.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1)))`
	additional = `a.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)`
)

func (p *Proxy) inMaintenance() (bool, error) {
	return maintained(p.U.Ctx, p.U.Tx, p.Server.ID())
}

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
	commands = append(commands,
		"echo '"+encode("import /dynamic/*.caddy\n")+"' | base64 -d | tee "+path+"/dynamic/Caddyfile > /dev/null",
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
	networks, err := p.networks()
	if err != nil {
		return nil, err
	}
	for _, network := range networks {
		commands = append(commands, "echo 'Ensuring network "+remote.Quote(network)+" exists...'", remote.NetworkEnsureCommand(network))
	}
	commands = append(commands,
		"echo 'Starting coolify-proxy.'",
		"docker compose -f "+file+" up -d --wait --remove-orphans",
		"echo 'Successfully started coolify-proxy.'",
	)
	return append(commands, connectNetworks...), nil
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

// networks is 'allNetworks' of collectDockerNetworksByServer() for a standalone server.
func (p *Proxy) networks() ([]string, error) {
	destinations, err := p.destinationNetworks()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(destinations, usable) {
		return []string{"coolify"}, nil
	}
	resources, err := p.resourceNetworks()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, network := range append(destinations, resources...) {
		if usable(network) && !slices.Contains(out, network) {
			out = append(out, network)
		}
	}
	return out, nil
}

// resourceNetworks are the networks of the services, the Compose applications and their running previews.
func (p *Proxy) resourceNetworks() ([]string, error) {
	rows, err := p.U.Tx.QueryContext(p.U.Ctx, `SELECT uuid, coalesce(docker_compose_raw, '') FROM services WHERE server_id=$1 AND deleted_at IS NULL ORDER BY id`, p.Server.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var uuid, source string
		if err := rows.Scan(&uuid, &source); err != nil {
			return nil, err
		}
		out = append(out, serviceNetworks(uuid, source)...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, query := range []string{
		`SELECT a.uuid FROM applications a WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND ` + onServer + ` ORDER BY a.id`,
		`SELECT a.uuid FROM applications a WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND ` + additional + ` ORDER BY a.id`,
		`SELECT a.uuid || '-' || v.pull_request_id FROM applications a JOIN application_previews v ON v.application_id=a.id
 WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND v.deleted_at IS NULL AND v.status LIKE 'running%' AND ` + onServer + `
 ORDER BY a.destination_type, a.destination_id, a.id, v.id`,
	} {
		list, err := p.strings(query)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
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

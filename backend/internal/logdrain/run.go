package logdrain

import (
	"context"
	"encoding/base64"

	"app/internal/apiwrite"
	settings "app/internal/config"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

const (
	container = "coolify-log-drain"

	// Change the version as StartLogDrain::CONFIG_VERSION. containerstatus.ClaimLogDrainRefresh checks it.
	composeFile = `
services:
  coolify-log-drain:
    image: cr.fluentbit.io/fluent/fluent-bit:5.1
    container_name: coolify-log-drain
    command: -c /fluent-bit.conf
    env_file:
      - .env
    volumes:
      - ./fluent-bit.conf:/fluent-bit.conf:ro
      - ./parsers.conf:/parsers.conf:ro
      - ./files:/files:ro
    ports:
      - 127.0.0.1:24224:24224
    labels:
      - coolify.managed=true
      - coolify.logDrainConfigVersion=5
    restart: unless-stopped
`
)

func readme(kind Type) string {
	return "# " + kind.Label() + " Log Drain\nThis log drain is based on [Fluent Bit](https://fluentbit.io/).\n\nFiles:\n" +
		"- `fluent-bit.conf` - configuration file for Fluent Bit\n" +
		"- `docker-compose.yml` - docker-compose file to run Fluent Bit\n" +
		"- `.env` - environment variables for Fluent Bit\n" +
		"- `files/` - your own files, such as credentials or certificates. Coolify does not overwrite them. Fluent Bit reads them at `/files`.\n"
}

// Stop is StopLogDrain.
func Stop(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	_, err := env.Remote.Run(ctx, server.Server, []string{"docker rm -f " + container}, remote.Opts{IgnoreErrors: true})
	return err
}

// Start is StartLogDrain: it writes the files of the Fluent Bit container and starts it. Without a log drain it does
// nothing. CloudWatch needs no container, because Docker sends the logs.
func Start(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	kind := Type(server.LogDrain.String)
	if kind.Label() == "" {
		return nil
	}
	if kind == Cloudwatch {
		return Stop(ctx, env, server)
	}
	var config *apiwrite.Map
	var networks []string
	if err := env.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := models.First[models.ServerSetting](u.Ctx, "id", "server_id=$1", server.ID)
		if err != nil {
			return err
		}
		if settings != nil {
			value, _ := apiwrite.Decode([]byte(settings.LogdrainConfig.Text(u.Crypt)))
			stored, _ := value.(*apiwrite.Map)
			config = stored.Child(string(kind))
		}
		networks, err = serviceNetworks(u, server.ID)
		return err
	}); err != nil {
		return err
	}
	if config == nil {
		config = apiwrite.M()
	}
	content, err := filesOf(kind, config, server.Name)
	if err != nil {
		return err
	}
	variables, err := envFile(content.env)
	if err != nil {
		return err
	}
	directory := settings.Get().Paths.Data + "/log-drains"
	composePath := directory + "/docker-compose.yml"
	write := func(text, path string) string {
		return "echo '" + base64.StdEncoding.EncodeToString([]byte(text)) + "' | base64 -d | tee " + path + " > /dev/null"
	}
	// The running drain is removed only after the checks above and the pull, so a wrong configuration or a slow download
	// does not stop the logs.
	commands := []string{
		"echo 'Saving configuration'",
		"mkdir -p " + directory,
		"mkdir -p " + directory + "/files",
		"chmod 700 " + directory + "/files",
		write(content.parsers, directory+"/parsers.conf"),
		write(content.config, directory+"/fluent-bit.conf"),
		write(composeFile, composePath),
		write(readme(kind), directory+"/README.md"),
		write(variables, directory+"/.env"),
		"echo 'Pulling Fluent Bit'",
		"docker compose -f " + composePath + " pull --quiet --ignore-pull-failures",
		"echo 'Starting Fluent Bit'",
		"docker rm -f " + container + " >/dev/null 2>&1 || true",
		"docker compose -f " + composePath + " up -d",
	}
	for _, network := range networks {
		commands = append(commands, "docker network connect "+remote.Quote(network)+" "+container+" >/dev/null 2>&1 || true")
	}
	_, err = env.Remote.Run(ctx, server.Server, commands, remote.Opts{})
	return err
}

// serviceNetworks are the networks of the services that connect to the network of their destination.
func serviceNetworks(u *apiwrite.Unit, server int64) ([]string, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT coalesce(d.network, w.network) FROM services s
 LEFT JOIN standalone_dockers d ON d.id=s.destination_id AND s.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=s.destination_id AND s.destination_type='App\Models\SwarmDocker'
 WHERE s.server_id=$1 AND s.connect_to_docker_network AND s.deleted_at IS NULL AND coalesce(d.network, w.network, '') NOT IN ('', '0') ORDER BY s.ctid`, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var networks []string
	seen := map[string]bool{}
	for rows.Next() {
		var network string
		if err := rows.Scan(&network); err != nil {
			return nil, err
		}
		if !seen[network] {
			seen[network] = true
			networks = append(networks, network)
		}
	}
	return networks, rows.Err()
}

<?php

namespace App\Actions\Database;

use App\Actions\Shared\EnsureContentFilesOnServer;
use App\Models\StandaloneCassandra;
use App\Traits\ExecutesDatabaseStartCommands;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;
use Symfony\Component\Yaml\Yaml;

class StartCassandra
{
    use AsAction, ExecutesDatabaseStartCommands;

    public const ENTRYPOINT_FILE = 'coolify-entrypoint.sh';

    public const ENTRYPOINT_PATH = '/usr/local/bin/coolify-entrypoint.sh';

    /**
     * Turns on password authentication, then starts the image entrypoint. In the background it waits for the
     * server and, on the first start, replaces the default cassandra/cassandra superuser with CASSANDRA_USER
     * and CASSANDRA_PASSWORD.
     */
    public const ENTRYPOINT_SCRIPT = <<<'BASH'
        #!/bin/bash
        set -e
        conf="${CASSANDRA_CONF:-/etc/cassandra}/cassandra.yaml"
        sed -i -E 's/^authenticator:.*/authenticator: PasswordAuthenticator/; s/^authorizer:.*/authorizer: CassandraAuthorizer/' "$conf"

        coolify_cql() {
            cqlsh -u "$1" -p "$2" -e "$3" > /dev/null 2>&1
        }

        coolify_setup_admin() {
            local user="$CASSANDRA_USER" password="$CASSANDRA_PASSWORD"
            local cql_user cql_password
            cql_user=$(printf '%s' "$user" | sed 's/"/""/g')
            cql_password=$(printf '%s' "$password" | sed "s/'/''/g")
            for _ in $(seq 1 120); do
                sleep 5
                if coolify_cql "$user" "$password" 'SELECT release_version FROM system.local'; then
                    return 0
                fi
                if coolify_cql cassandra cassandra 'SELECT release_version FROM system.local'; then
                    if [ "$user" = cassandra ]; then
                        coolify_cql cassandra cassandra "ALTER ROLE cassandra WITH PASSWORD = '$cql_password'"
                    else
                        coolify_cql cassandra cassandra "CREATE ROLE IF NOT EXISTS \"$cql_user\" WITH PASSWORD = '$cql_password' AND SUPERUSER = true AND LOGIN = true" \
                            && coolify_cql "$user" "$password" 'DROP ROLE cassandra'
                    fi
                    if coolify_cql "$user" "$password" 'SELECT release_version FROM system.local'; then
                        echo 'Coolify: the admin role is ready.'

                        return 0
                    fi
                fi
            done
            echo 'Coolify: could not log in with the admin user or create it.' >&2
        }

        coolify_setup_admin &
        exec docker-entrypoint.sh "$@"
        BASH;

    public StandaloneCassandra $database;

    public array $commands = [];

    public string $configuration_dir;

    private string $resolvedCassandraUser;

    private string $resolvedCassandraPassword;

    public function handle(StandaloneCassandra $database, ?Activity $activity = null)
    {
        $this->database = $database;

        $container_name = $this->database->uuid;
        $this->configuration_dir = database_configuration_dir().'/'.$container_name;

        $this->commands = [
            "echo 'Starting database.'",
            ...closeDataDirectoryCommands($this->database->destination->server),
            "mkdir -p $this->configuration_dir",
        ];

        $persistent_storages = $this->generate_local_persistent_volumes();
        $persistent_file_volumes = $this->database->fileStorages()->get();
        array_push($this->commands, ...EnsureContentFilesOnServer::echoCommands($persistent_file_volumes, $this->database->destination->server));
        $volume_names = $this->generate_local_persistent_volumes_only_volume_names();
        $environment_variables = $this->generate_environment_variables();

        $docker_compose = [
            'services' => [
                $container_name => [
                    'image' => $this->database->image,
                    'container_name' => $container_name,
                    'environment' => $environment_variables,
                    'restart' => RESTART_MODE,
                    'networks' => [
                        $this->database->destination->network,
                    ],
                    'ulimits' => [
                        'nofile' => [
                            'soft' => 262144,
                            'hard' => 262144,
                        ],
                    ],
                    'labels' => defaultDatabaseLabels($this->database)->toArray(),
                    'healthcheck' => $this->database->healthCheckConfiguration([
                        'CMD-SHELL', 'cqlsh -u '.escapeshellarg($this->resolvedCassandraUser).' -p '.escapeshellarg($this->resolvedCassandraPassword)." -e 'SELECT release_version FROM system.local' > /dev/null 2>&1",
                    ]),
                    'mem_limit' => $this->database->limits_memory,
                    'memswap_limit' => $this->database->limits_memory_swap,
                    'mem_swappiness' => $this->database->limits_memory_swappiness,
                    'mem_reservation' => $this->database->limits_memory_reservation,
                    'cpus' => (float) $this->database->limits_cpus,
                    'cpu_shares' => $this->database->limits_cpu_shares,
                ],
            ],
            'networks' => [
                $this->database->destination->network => [
                    'external' => true,
                    'name' => $this->database->destination->network,
                    'attachable' => true,
                ],
            ],
        ];
        if (! is_null($this->database->limits_cpuset)) {
            data_set($docker_compose, "services.{$container_name}.cpuset", $this->database->limits_cpuset);
        }
        if ($this->database->destination->server->isLogDrainEnabled() && $this->database->isLogDrainEnabled()) {
            $docker_compose['services'][$container_name]['logging'] = generate_log_drain_configuration($this->database->destination->server);
        }
        if (count($this->database->ports_mappings_array) > 0) {
            $docker_compose['services'][$container_name]['ports'] = $this->database->ports_mappings_array;
        }

        // The official image has no setting for authentication, so a wrapper turns it on and creates the admin role.
        $this->commands[] = "echo '".base64_encode(self::ENTRYPOINT_SCRIPT)."' | base64 -d | tee $this->configuration_dir/".self::ENTRYPOINT_FILE.' > /dev/null';
        $docker_compose['services'][$container_name]['entrypoint'] = ['bash', self::ENTRYPOINT_PATH];
        $docker_compose['services'][$container_name]['command'] = ['cassandra', '-f'];
        $docker_compose['services'][$container_name]['volumes'] = [[
            'type' => 'bind',
            'source' => $this->configuration_dir.'/'.self::ENTRYPOINT_FILE,
            'target' => self::ENTRYPOINT_PATH,
            'read_only' => true,
        ]];

        if (count($persistent_storages) > 0) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'],
                $persistent_storages
            );
        }

        if (count($persistent_file_volumes) > 0) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'],
                $persistent_file_volumes->map(function ($item) {
                    return "$item->fs_path:$item->mount_path";
                })->toArray()
            );
        }
        if (count($volume_names) > 0) {
            $docker_compose['volumes'] = $volume_names;
        }

        // Add custom docker run options
        $docker_run_options = convertDockerRunToCompose($this->database->custom_docker_run_options);
        $docker_compose = generateCustomDockerRunOptionsForDatabases($docker_run_options, $docker_compose, $container_name, $this->database->destination->network);

        if (! $this->database->isHealthcheckEnabled()) {
            unset($docker_compose['services'][$container_name]['healthcheck']);
        }
        $docker_compose = Yaml::dump($docker_compose, 10);
        $docker_compose_base64 = base64_encode($docker_compose);
        $this->commands[] = "echo '{$docker_compose_base64}' | base64 -d | tee $this->configuration_dir/docker-compose.yml > /dev/null";
        $readme = generate_readme_file($this->database->name, now());
        $this->commands[] = "echo '{$readme}' | tee $this->configuration_dir/README.md > /dev/null";
        $this->commands[] = 'echo '.escapeshellarg("Pulling {$database->image} image.");
        array_push($this->commands, ...$this->pullImageCommands("{$this->configuration_dir}/docker-compose.yml"));
        $this->commands[] = dockerStopCommand(30, $container_name, $this->database->destination->server).' 2>/dev/null || true';
        $this->commands[] = "docker rm -f $container_name 2>/dev/null || true";
        $this->commands[] = "docker compose -f $this->configuration_dir/docker-compose.yml up -d";
        $this->commands[] = "echo 'Database started.'";

        return $this->executeDatabaseStartCommands($this->commands, $database, $activity);
    }

    private function generate_local_persistent_volumes()
    {
        $local_persistent_volumes = [];
        foreach ($this->database->persistentStorages as $persistentStorage) {
            if ($persistentStorage->host_path !== '' && $persistentStorage->host_path !== null) {
                $local_persistent_volumes[] = $persistentStorage->host_path.':'.$persistentStorage->mount_path;
            } else {
                $volume_name = $persistentStorage->name;
                $local_persistent_volumes[] = $volume_name.':'.$persistentStorage->mount_path;
            }
        }

        return $local_persistent_volumes;
    }

    private function generate_local_persistent_volumes_only_volume_names()
    {
        $local_persistent_volumes_names = [];
        foreach ($this->database->persistentStorages as $persistentStorage) {
            if ($persistentStorage->host_path) {
                continue;
            }
            $name = $persistentStorage->name;
            $local_persistent_volumes_names[$name] = $persistentStorage->dockerComposeVolumeDefinition();
        }

        return $local_persistent_volumes_names;
    }

    private function generate_environment_variables()
    {
        $environment_variables = collect();
        $this->resolvedCassandraUser = (string) $this->database->cassandra_admin_user;
        $this->resolvedCassandraPassword = (string) $this->database->cassandra_admin_password;
        foreach ($this->database->runtime_environment_variables as $env) {
            $rawValue = (string) $this->database->resolveSecretManagerEnvironmentVariableValue($env);
            $resolvedValue = (string) $this->database->formatEnvironmentVariableValue($env, $rawValue);
            // Credentials below are placed directly in the compose file (healthcheck, command).
            $composeFileValue = $this->database->formatComposeFileValue($env, $rawValue);
            $environment_variables->push($env->key.'='.$resolvedValue);
            if ($env->key === 'CASSANDRA_USER') {
                $this->resolvedCassandraUser = $composeFileValue;
            } elseif ($env->key === 'CASSANDRA_PASSWORD') {
                $this->resolvedCassandraPassword = $composeFileValue;
            }
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'CASSANDRA_USER')) {
            $environment_variables->push("CASSANDRA_USER={$this->database->cassandra_admin_user}");
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'CASSANDRA_PASSWORD')) {
            $environment_variables->push("CASSANDRA_PASSWORD={$this->database->cassandra_admin_password}");
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'CASSANDRA_CLUSTER_NAME')) {
            $environment_variables->push('CASSANDRA_CLUSTER_NAME=Coolify Cluster');
        }

        $this->addCoolifyEnvironmentVariables($environment_variables);

        return $environment_variables->all();
    }
}

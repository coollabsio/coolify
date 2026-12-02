<?php

namespace App\Actions\Database;

use App\Actions\Shared\EnsureContentFilesOnServer;
use App\Exceptions\DatabaseStartException;
use App\Helpers\SslHelper;
use App\Models\SslCertificate;
use App\Models\StandalonePostgresql;
use App\Support\PostgresUser;
use App\Traits\ExecutesDatabaseStartCommands;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;
use Symfony\Component\Yaml\Yaml;

class StartPostgresql
{
    use AsAction, ExecutesDatabaseStartCommands;

    public StandalonePostgresql $database;

    public array $commands = [];

    public array $init_scripts = [];

    public string $configuration_dir;

    private ?SslCertificate $ssl_certificate = null;

    private string $resolvedPostgresUser;

    private string $resolvedPostgresDatabase;

    public function handle(StandalonePostgresql $database, ?Activity $activity = null)
    {
        $this->database = $database;
        $container_name = $this->database->uuid;
        $this->configuration_dir = database_configuration_dir().'/'.$container_name;

        $this->commands = [
            "echo 'Starting database.'",
            "echo 'Creating directories.'",
            ...closeDataDirectoryCommands($this->database->destination->server),
            "mkdir -p $this->configuration_dir",
            "mkdir -p $this->configuration_dir/docker-entrypoint-initdb.d/",
            "echo 'Directories created successfully.'",
        ];

        if (! $this->database->enable_ssl) {
            $this->commands[] = "rm -rf $this->configuration_dir/ssl";

            $this->database->sslCertificates()->delete();

            $this->database->fileStorages()
                ->where('resource_type', $this->database->getMorphClass())
                ->where('resource_id', $this->database->id)
                ->get()
                ->filter(function ($storage) {
                    return in_array($storage->mount_path, [
                        '/var/lib/postgresql/certs/server.crt',
                        '/var/lib/postgresql/certs/server.key',
                    ]);
                })
                ->each(function ($storage) {
                    $storage->delete();
                });
        } else {
            $this->commands[] = "echo 'Setting up SSL for this database.'";
            $this->commands[] = "mkdir -p $this->configuration_dir/ssl";

            $server = $this->database->destination->server;
            $caCert = $server->ensureCaCertificate() ?? throw DatabaseStartException::missingCaCertificate();
            array_push($this->commands, ...SslHelper::caCertificateFileCommands($caCert->ssl_certificate));

            $this->ssl_certificate = $this->database->sslCertificates()->first();

            if (! $this->ssl_certificate) {
                $this->commands[] = "echo 'No SSL certificate found, generating new SSL certificate for this database.'";
                $this->ssl_certificate = SslHelper::generateSslCertificate(
                    commonName: $this->database->uuid,
                    resourceType: $this->database->getMorphClass(),
                    resourceId: $this->database->id,
                    serverId: $server->id,
                    caCert: $caCert->ssl_certificate,
                    caKey: $caCert->ssl_private_key,
                    configurationDir: $this->configuration_dir,
                    mountPath: '/var/lib/postgresql/certs',
                );
            }
        }

        $persistent_storages = $this->generate_local_persistent_volumes();
        $persistent_file_volumes = $this->database->fileStorages()->get();
        array_push($this->commands, ...EnsureContentFilesOnServer::echoCommands($persistent_file_volumes, $this->database->destination->server));
        $volume_names = $this->generate_local_persistent_volumes_only_volume_names();
        $environment_variables = $this->generate_environment_variables();
        $this->generate_init_scripts();
        $this->add_custom_conf();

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
                    'labels' => defaultDatabaseLabels($this->database)->toArray(),
                    'healthcheck' => $this->database->healthCheckConfiguration([
                        'CMD', 'psql', ...$this->healthCheckHostArguments(), ...$this->database->healthCheckPortArguments($this->database->postgres_conf), '-U', $this->resolvedPostgresUser, '-d', $this->resolvedPostgresDatabase, '-c', 'SELECT 1',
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

        if (filled($this->database->limits_cpuset)) {
            data_set($docker_compose, "services.{$container_name}.cpuset", $this->database->limits_cpuset);
        }

        if ($this->database->destination->server->isLogDrainEnabled() && $this->database->isLogDrainEnabled()) {
            $docker_compose['services'][$container_name]['logging'] = generate_log_drain_configuration($this->database->destination->server);
        }

        if (count($this->database->ports_mappings_array) > 0) {
            $docker_compose['services'][$container_name]['ports'] = $this->database->ports_mappings_array;
        }

        $docker_compose['services'][$container_name]['volumes'] ??= [];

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

        if (count($this->init_scripts) > 0) {
            foreach ($this->init_scripts as $init_script) {
                $docker_compose['services'][$container_name]['volumes'] = array_merge(
                    $docker_compose['services'][$container_name]['volumes'],
                    [[
                        'type' => 'bind',
                        'source' => $init_script,
                        'target' => '/docker-entrypoint-initdb.d/'.basename($init_script),
                        'read_only' => true,
                    ]]
                );
            }
        }

        $command = ['postgres'];

        if (filled($this->database->postgres_conf)) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'],
                [[
                    'type' => 'bind',
                    'source' => $this->configuration_dir.'/custom-postgres.conf',
                    'target' => '/etc/postgresql/postgresql.conf',
                    'read_only' => true,
                ]]
            );
            $command = array_merge($command, ['-c', 'config_file=/etc/postgresql/postgresql.conf']);
        }

        if ($this->database->enable_ssl) {
            $command = array_merge($command, [
                '-c', 'ssl=on',
                '-c', 'ssl_cert_file=/var/lib/postgresql/certs/server.crt',
                '-c', 'ssl_key_file=/var/lib/postgresql/certs/server.key',
            ]);
        }

        // Add custom docker run options
        $docker_run_options = convertDockerRunToCompose($this->database->custom_docker_run_options);
        $docker_compose = generateCustomDockerRunOptionsForDatabases($docker_run_options, $docker_compose, $container_name, $this->database->destination->network);

        if (count($command) > 1) {
            // The Supabase image keeps its config (listen_addresses, preloaded extensions) in /etc/postgresql and starts
            // with "postgres -D /etc/postgresql". Keep that directory when this command replaces the image CMD.
            if (blank($this->database->postgres_conf) && PostgresUser::isSupabaseImage($this->database->image)) {
                array_splice($command, 1, 0, ['-D', '/etc/postgresql']);
            }
            $docker_compose['services'][$container_name]['command'] = $command;
        }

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
        if ($this->database->enable_ssl) {
            $this->commands[] = "docker compose -f $this->configuration_dir/docker-compose.yml run --rm --no-deps --user root --entrypoint chown $container_name postgres:postgres /var/lib/postgresql/certs/server.key /var/lib/postgresql/certs/server.crt < /dev/null";
        }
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
            $local_persistent_volumes_names[$name] = [
                'name' => $name,
                'external' => false,
            ];
        }

        return $local_persistent_volumes_names;
    }

    /**
     * @return list<string>
     */
    private function healthCheckHostArguments(): array
    {
        $host = PostgresUser::clientHost($this->database->image);

        return $host === null ? [] : ['-h', $host];
    }

    private function generate_environment_variables()
    {
        $environment_variables = collect();
        $this->resolvedPostgresUser = (string) $this->database->postgres_user;
        $this->resolvedPostgresDatabase = (string) $this->database->postgres_db;
        $postgresPassword = (string) $this->database->postgres_password;
        foreach ($this->database->runtime_environment_variables as $env) {
            $rawValue = (string) $this->database->resolveSecretManagerEnvironmentVariableValue($env);
            $resolvedValue = (string) $this->database->formatEnvironmentVariableValue($env, $rawValue);
            // Credentials below are placed directly in the compose file (healthcheck, command).
            $composeFileValue = $this->database->formatComposeFileValue($env, $rawValue);
            $environment_variables->push($env->key.'='.$resolvedValue);
            if ($env->key === 'POSTGRES_USER') {
                $this->resolvedPostgresUser = $composeFileValue;
            } elseif ($env->key === 'POSTGRES_DB') {
                $this->resolvedPostgresDatabase = $composeFileValue;
            } elseif ($env->key === 'POSTGRES_PASSWORD') {
                $postgresPassword = $resolvedValue;
            }
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'POSTGRES_USER')) {
            $environment_variables->push("POSTGRES_USER={$this->database->postgres_user}");
        }
        if (! $this->hasEnvironmentVariable($environment_variables, 'PGUSER')) {
            $environment_variables->push("PGUSER={$this->database->postgres_user}");
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'POSTGRES_PASSWORD')) {
            $environment_variables->push("POSTGRES_PASSWORD={$this->database->postgres_password}");
        }
        // psql in the healthcheck, backups, and restores reads PGPASSWORD when pg_hba.conf requires a password for local connections.
        if (! $this->hasEnvironmentVariable($environment_variables, 'PGPASSWORD')) {
            $environment_variables->push("PGPASSWORD={$postgresPassword}");
        }

        if (! $this->hasEnvironmentVariable($environment_variables, 'POSTGRES_DB')) {
            $environment_variables->push("POSTGRES_DB={$this->database->postgres_db}");
        }

        // The image reads these only when it creates the data directory on the first start.
        if (filled($this->database->postgres_initdb_args) && ! $this->hasEnvironmentVariable($environment_variables, 'POSTGRES_INITDB_ARGS')) {
            $environment_variables->push("POSTGRES_INITDB_ARGS={$this->database->postgres_initdb_args}");
        }
        if (filled($this->database->postgres_host_auth_method) && ! $this->hasEnvironmentVariable($environment_variables, 'POSTGRES_HOST_AUTH_METHOD')) {
            $environment_variables->push("POSTGRES_HOST_AUTH_METHOD={$this->database->postgres_host_auth_method}");
        }

        $this->addCoolifyEnvironmentVariables($environment_variables);

        return $environment_variables->all();
    }

    private function generate_init_scripts()
    {
        // find instead of a shell glob: a non-root SSH user cannot read the directory to expand it.
        $this->commands[] = "find $this->configuration_dir/docker-entrypoint-initdb.d -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null || true";

        if (blank($this->database->init_scripts) || count($this->database->init_scripts) === 0) {
            return;
        }

        foreach ($this->database->init_scripts as $init_script) {
            $filename = data_get($init_script, 'filename');
            $content = data_get($init_script, 'content');

            // Normalise filename without rejecting legacy values so previously created
            // init scripts keep deploying. basename() strips any directory components
            // (path traversal) and escapeshellarg() contains every shell metacharacter
            // in the tee target. Livewire / API validate new filenames up front.
            $filename = basename((string) $filename);

            $target_path = "$this->configuration_dir/docker-entrypoint-initdb.d/{$filename}";
            $escaped_target = escapeshellarg($target_path);
            $content_base64 = base64_encode($content);
            $this->commands[] = "echo '{$content_base64}' | base64 -d | tee {$escaped_target} > /dev/null";
            // The entrypoint runs init scripts as the postgres user; a strict server umask leaves the file unreadable.
            $this->commands[] = "chmod 644 {$escaped_target}";
            $this->init_scripts[] = $target_path;
        }
    }

    private function add_custom_conf()
    {
        $filename = 'custom-postgres.conf';
        $config_file_path = "$this->configuration_dir/$filename";

        if (blank($this->database->postgres_conf)) {
            $this->commands[] = "rm -f $config_file_path";

            return;
        }

        $content = $this->database->postgres_conf;
        if (! str($content)->contains('listen_addresses')) {
            $content .= "\nlisten_addresses = '*'";
            $this->database->postgres_conf = $content;
            $this->database->save();
        }
        $content_base64 = base64_encode($content);
        $this->commands[] = "echo '{$content_base64}' | base64 -d | tee $config_file_path > /dev/null";
        // The container user must read the read-only mount; a strict server umask leaves the file unreadable.
        $this->commands[] = "chmod 644 $config_file_path";
    }
}

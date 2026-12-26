<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentVariable;
use App\Models\LocalFileVolume;
use Illuminate\Support\Facades\DB;
use Tests\Golden\Support\GoldenHarness;
use Tests\Support\LaravelGoDeployments;

/*
 * Resources with a compose_parsing_version below 5: the deployment, the preview, the start of a service, the load of a
 * Compose file and the deletion of a preview, each in every old version.
 */
return (function (): array {
    $deployment = 'livedeployment0000000001';
    $commit = '0123456789abcdef0123456789abcdef01234567';
    $compose = <<<'YAML'
        services:
          web:
            build: .
            env_file: [.env.defaults]
            environment:
              - SERVICE_FQDN_WEB_3000
              - 'API=http://${SERVICE_FQDN_API}'
              - 'TOKEN=$SERVICE_PASSWORD_WEB'
              - 'MODE=${MODE:-production}'
            volumes:
              - 'web-data:/data'
              - './config/app.conf:/etc/app.conf'
              - '/srv/shared:/shared:ro'
          api:
            image: 'nginx:1.27'
            restart: 'no'
            networks: [internal, backend]
            environment:
              DATABASE: $DATABASE_URL
              GREETING: hello
              HOST: '${SERVICE_NAME_WEB}'
          db:
            image: 'postgres:16'
            volumes:
              - {type: volume, source: db-data, target: /var/lib/postgresql/data}
              - {type: bind, source: ./init, target: /docker-entrypoint-initdb.d, read_only: true}
        volumes:
          web-data:
          db-data: {driver: local}
        networks:
          internal:
          shared: {external: true}
        YAML;
    $server = [
        ['match' => 'docker version --format', 'stdout' => '27.0.1'],
        ['match' => 'docker buildx version', 'stdout' => 'available'],
        ['match' => 'echo $HOME', 'stdout' => '/root'],
        ['match' => '__COOLIFY_COMPOSE_SYMLINK__', 'stdout' => $compose],
        ['match' => 'cat-file blob', 'stdout' => $compose],
        ['match' => 'found=inside', 'stdout' => 'inside', 'optional' => true],
    ];
    $fixture = [
        'versions' => ['coolify' => '4.0.0-golden', 'helper' => '1.0.0-golden'],
        'server' => ['uuid' => 'liveserver00000000000001', 'name' => 'live-server', 'ip' => '10.0.0.1', 'user' => 'root'],
        'project' => ['uuid' => 'liveproject0000000000001', 'name' => 'Live Project', 'environment' => 'production'],
        'deployment' => ['uuid' => $deployment],
        'application' => ['uuid' => 'livedeployapp00000000001', 'name' => 'live-stack', 'build_pack' => 'dockercompose', 'git_repository' => 'https://github.com/coollabsio/coolify-examples', 'git_branch' => 'main',
            'base_directory' => '/', 'docker_compose_location' => '/docker-compose.yaml', 'ports_exposes' => '80', 'domains' => null],
    ];
    $preview = array_replace_recursive($fixture, ['deployment' => ['pull_request_id' => 7], 'application' => ['settings' => ['is_preview_deployments_enabled' => true]],
        'preview' => ['uuid' => 'livepreview0000000000001', 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/coollabsio/coolify-examples/pull/7', 'is_fork_pull_request' => false]]);
    // The Traefik routers of the legacy parser get new names in each parse.
    $normalize = function (array $result): array {
        $names = [];
        $rename = function (mixed $value) use (&$rename, &$names): mixed {
            if (is_array($value)) {
                return array_combine(array_map($rename, array_keys($value)), array_map($rename, $value));
            }
            if (! is_string($value)) {
                return $value;
            }
            $value = preg_replace_callback("/(echo ')([A-Za-z0-9+\/=]{40,})(')/", fn (array $match): string => $match[1].(mb_check_encoding((string) base64_decode($match[2], true), 'UTF-8') ? base64_decode($match[2]) : $match[2]).$match[3], $value);

            return preg_replace_callback('/(https?-\d+-|\b\d+-)([a-z0-9]{24})(?=[-.\s"\'`,]|$)/', function (array $match) use (&$names): string {
                return $match[1].($names[$match[2]] ??= $match[2] === 'livedeployapp00000000001' ? $match[2] : '<router '.count($names).'>');
            }, $value);
        };

        return $rename(LaravelGoDeployments::normalize($result));
    };
    $deploy = function (array $fixture, Closure $seed, array $ssh = [], array $more = []) use ($server, $normalize, $commit): array {
        return $more + [
            'job' => ApplicationDeploymentJob::class,
            'args' => ['application_deployment_queue_id' => 1],
            'seed' => function () use ($fixture, $seed) {
                GoldenHarness::seedDeployment($fixture);
                $seed(Application::firstOrFail());
            },
            'before' => function () {
                ApplicationDeploymentJob::$batch_counter = 0;
                config(['constants.coolify.version' => '4.0.0-golden']);
            },
            'ssh' => [...$ssh, ...$server, ['match' => 'git ls-remote', 'stdout' => "$commit\trefs/heads/main"], ['match' => 'docker image inspect', 'stdout' => 'null']],
            'outcome' => 'done',
            'normalize' => $normalize,
        ];
    };
    $stack = function (string $version, array $columns = [], array $settings = []) {
        return function (Application $application) use ($version, $columns, $settings) {
            DB::table('applications')->update(['compose_parsing_version' => $version, 'docker_compose_domains' => json_encode([
                'web' => ['domain' => 'https://shop.example.com:3000,https://www.example.com/shop', 'redirect' => 'www'], 'api' => ['domain' => 'http://api.example.com'],
            ]), ...$columns]);
            $settings === [] || DB::table('application_settings')->update($settings);
            foreach (['SERVICE_PASSWORD_WEB' => 'fixed-password', 'MODE' => 'staging', 'DATABASE_URL' => 'postgres://db/shop'] as $key => $value) {
                EnvironmentVariable::create(['key' => $key, 'value' => $value, 'resourceable_type' => Application::class, 'resourceable_id' => $application->id]);
            }
            EnvironmentVariable::firstOrNew(['key' => 'SERVICE_PASSWORD_WEB', 'is_preview' => true, 'resourceable_type' => Application::class, 'resourceable_id' => $application->id])->fill(['value' => 'fixed-preview-password'])->save();
            LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => 'livefile0000000000000001', 'fs_path' => '/data/coolify/applications/livedeployapp00000000001/config/app.conf', 'mount_path' => '/etc/app.conf', 'content' => 'a=1',
                'is_directory' => false, 'resource_type' => Application::class, 'resource_id' => $application->id]));
        };
    };
    $status = fn (string $expected): Closure => fn (array $result) => expect(last(last($result['rows']['application_deployment_queues']['changed'])['status']))->toBe($expected);
    $finished = $status('finished');
    // PHP sorts the variables of the hash by their encrypted values, which are new in each run.
    $anyHash = function (array $result): array {
        foreach ($result['rows']['services']['changed'] ?? [] as $id => $columns) {
            if (isset($columns['config_hash'])) {
                $result['rows']['services']['changed'][$id]['config_hash'][1] = '<hash>';
            }
        }

        return $result;
    };
    // A case of another file, with its resource in the given version.
    $borrowed = function (string $file, string $case, string $table, string $version, array $more = []) use ($anyHash): array {
        static $files = [];
        $source = $files[$file] ??= require __DIR__."/$file.php";
        $original = $source['cases'][$case] ?? throw new InvalidArgumentException("No case $case in $file.");

        return [...$original, 'seed' => $original['seed'] ?? $source['seed'], 'check' => null, ...$more, 'normalize' => fn (array $result): array => $anyHash(($original['normalize'] ?? fn (array $result): array => $result)($result)), 'before' => function () use ($original, $table, $version) {
            DB::table($table)->update(['compose_parsing_version' => $version]);
            ($original['before'] ?? fn () => null)();
        }];
    };

    $cases = ['stops a preview whose build path leaves the repository' => $deploy($preview, $stack('4'), [['match' => 'found=inside', 'stdout' => 'outside ./link', 'optional' => true]], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => function (array $result) use ($status) {
        $status('failed')($result);
        expect(json_encode($result['rows'], JSON_UNESCAPED_SLASHES))->toContain('the build path ./link in the Docker Compose file')
            ->and(json_encode($result['outside']['ssh']))->not->toContain('docker compose --project-name');
    }])];
    foreach (['1', '2', '3', '4'] as $version) {
        $cases += [
            "deploys an application of version $version" => $deploy($fixture, $stack($version), more: ['check' => $finished]),
            "deploys an application of version $version with sudo, settings and another network" => $deploy(array_replace_recursive($fixture, ['server' => ['user' => 'ubuntu']]), $stack($version, settings: [
                'connect_to_docker_network' => true, 'is_log_drain_enabled' => true, 'is_consistent_container_name_enabled' => true, 'is_container_label_escape_enabled' => false, 'is_gzip_enabled' => false, 'include_source_commit_in_build' => true,
            ]), more: ['check' => $finished]),
            "deploys a preview of version $version" => $deploy($preview, $stack($version), more: ['check' => $finished]),
            "deploys a preview of version $version that keeps its repository" => $deploy($preview, $stack($version, settings: ['is_preserve_repository_enabled' => true]), more: ['check' => $finished]),
            "restarts an application of version $version" => $deploy($fixture, function (Application $application) use ($stack, $version) {
                $stack($version)($application);
                ApplicationDeploymentQueue::query()->update(['restart_only' => true]);
            }, more: ['check' => $finished]),
            "deploys the raw file of version $version" => $deploy($fixture, $stack($version, settings: ['is_raw_compose_deployment_enabled' => true]), more: ['check' => $finished]),
            "stops at an invalid file of version $version" => $deploy($fixture, $stack($version), [['match' => '__COOLIFY_COMPOSE_SYMLINK__', 'stdout' => "services: {}\n"]], ['outcome' => 'failed', 'check' => $status('failed')]),
            "starts a service of version $version" => $borrowed('deploysvc_start', 'starts a service with applications, databases and files', 'services', $version),
            "starts a service of version $version with sudo" => $borrowed('deploysvc_start', 'starts a service with sudo and connects its containers to the destination network', 'services', $version),
            "restarts a service of version $version" => $borrowed('deploysvc_start', 'restarts a service after it has all images', 'services', $version),
            "starts one application of a service of version $version" => $borrowed('deploysvc_start', 'starts one application of a service', 'services', $version),
            "does not start a service of version $version when its files cannot be written" => $borrowed('deploysvc_start', 'does not start a service when its files cannot be written', 'services', $version),
            "loads the file of an application of version $version" => $borrowed('deploysvc_compose', 'loads the file of a public repository', 'applications', $version),
            "loads the file of an application of version $version with sudo" => $borrowed('deploysvc_compose', 'loads the file with sudo from a folder of the repository', 'applications', $version),
            "deletes a preview of version $version" => $borrowed('misc', 'deletes a preview of a Compose application with sudo', 'applications', $version),
        ];
    }

    return ['seed' => fn () => null, 'cases' => $cases];
})();

<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    config(['constants.ssh.mux_enabled' => false]);
    Bus::fake();
    Queue::fake();
    Process::fake(['*' => Process::result(output: '')]);

    $team = Team::factory()->create();
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => $privateKey->id,
    ]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = $project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $project->id]);
});

function longBindCompose(string $source, string $options): string
{
    return <<<YAML
services:
  probe:
    image: alpine:3.22
    volumes:
      - type: bind
        source: {$source}
        target: /fixture
{$options}
YAML;
}

const LONG_BIND_STRICT_OPTIONS = <<<'YAML'
        read_only: true
        bind:
          create_host_path: false
YAML;

const LONG_BIND_READ_ONLY_OPTIONS = <<<'YAML'
        read_only: true
YAML;

/**
 * Parses the Compose file as a Service or a Compose Application, twice like a second save.
 *
 * @param  array<string, string>  $variables  Environment variables that the resource sets before the parse
 * @return array{volume: mixed, volumes: array<int, mixed>, storages: Collection, directory: string}
 */
function parseLongBind(string $kind, string $compose, array $variables = []): array
{
    if ($kind === 'service') {
        $resource = Service::factory()->create([
            'docker_compose_raw' => $compose,
            'environment_id' => test()->environment->id,
            'server_id' => test()->destination->server_id,
            'destination_id' => test()->destination->id,
            'destination_type' => test()->destination->getMorphClass(),
        ])->fresh();
        foreach ($variables as $key => $value) {
            $resource->environment_variables()->create(['key' => $key, 'value' => $value]);
        }
        serviceParser($resource);
        $parsed = serviceParser($resource->fresh())->toArray();
        $owner = $resource->applications()->firstOrFail();
        $directory = base_configuration_dir().'/services/'.$resource->uuid;
    } else {
        $resource = Application::factory()->create([
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => $compose,
            'environment_id' => test()->environment->id,
            'destination_id' => test()->destination->id,
            'destination_type' => test()->destination->getMorphClass(),
        ])->fresh();
        foreach ($variables as $key => $value) {
            $resource->environment_variables()->create(['key' => $key, 'value' => $value]);
        }
        applicationParser($resource);
        $parsed = applicationParser($resource->fresh())->toArray();
        $owner = $resource;
        $directory = base_configuration_dir().'/applications/'.$resource->uuid;
    }

    return [
        'volume' => $parsed['services']['probe']['volumes'][0],
        'volumes' => $parsed['services']['probe']['volumes'],
        'storages' => $owner->fileStorages()->where('mount_path', '/fixture')->get(),
        'directory' => $directory,
    ];
}

it('keeps a non-creating long-form bind and does not manage its host path', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose('/opt/strict-bind-repro/missing-directory', LONG_BIND_STRICT_OPTIONS));

    expect($result['volume'])->toBe([
        'type' => 'bind',
        'source' => '/opt/strict-bind-repro/missing-directory',
        'target' => '/fixture',
        'read_only' => true,
        'bind' => ['create_host_path' => false],
    ])->and($result['storages'])->toBeEmpty();
})->with(['service', 'application']);

it('resolves the relative source of a non-creating long-form bind', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose('./missing', LONG_BIND_STRICT_OPTIONS));

    expect($result['volume']['source'])->toBe($result['directory'].'/missing')
        ->and($result['volume']['bind'])->toBe(['create_host_path' => false])
        ->and($result['storages'])->toBeEmpty();
})->with(['service', 'application']);

it('keeps the options of a long-form bind that Coolify manages', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose('./data', LONG_BIND_READ_ONLY_OPTIONS));

    expect($result['volume'])->toBe([
        'type' => 'bind',
        'source' => $result['directory'].'/data',
        'target' => '/fixture',
        'read_only' => true,
        // Short syntax always created a missing source; Docker Compose before v2.30 does not do that for long syntax.
        'bind' => ['create_host_path' => true],
    ])->and($result['storages']->pluck('fs_path')->all())->toBe([$result['directory'].'/data']);
})->with(['service', 'application']);

it('removes volume keys that Docker Compose rejects from a long-form bind', function (string $kind, string $source) {
    $result = parseLongBind($kind, longBindCompose($source, <<<'YAML'
        mode: "0755"
YAML));

    expect($result['volume'])->not->toHaveKey('mode')
        ->and($result['volume']['bind'])->toBe(['create_host_path' => true]);
})->with(['service', 'application'])->with(['./entrypoint.sh', '/var/run/docker.sock']);

it('removes the storage that an earlier save created when a bind keeps its missing host path', function (string $kind) {
    $first = parseLongBind($kind, longBindCompose('/opt/strict-bind-repro/missing-directory', LONG_BIND_READ_ONLY_OPTIONS));
    expect($first['storages'])->toHaveCount(1);

    $owner = $first['storages']->first()->resource;
    $resource = $kind === 'service' ? $owner->service : $owner;
    $resource->update(['docker_compose_raw' => longBindCompose('/opt/strict-bind-repro/missing-directory', LONG_BIND_STRICT_OPTIONS)]);
    $kind === 'service' ? serviceParser($resource->fresh()) : applicationParser($resource->fresh());

    expect($owner->fileStorages()->where('mount_path', '/fixture')->exists())->toBeFalse();
})->with(['service', 'application']);

it('does not give a long-form bind the mode of an earlier short-syntax volume', function (string $kind) {
    $result = parseLongBind($kind, <<<'YAML'
services:
  probe:
    image: alpine:3.22
    volumes:
      - 'database_data:/backup/data:ro'
      - '/var/run/docker.sock:/var/run/docker.sock:ro'
      - type: bind
        source: /var/backups
        target: /archive
        read_only: false
YAML);

    expect($result['volumes'][1])->toBe('/var/run/docker.sock:/var/run/docker.sock:ro')
        ->and($result['volumes'][2])->toBe([
            'type' => 'bind',
            'source' => '/var/backups',
            'target' => '/archive',
            'read_only' => false,
            'bind' => ['create_host_path' => true],
        ]);
})->with(['service', 'application']);

it('keeps a ${VAR:-default} long-form bind source for Docker Compose', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose("'\${AO_CONFIG_FILE:-./agent-orchestrator.yaml}'", LONG_BIND_READ_ONLY_OPTIONS));
    // The relative default points to the resource directory, like a relative source without a variable.
    $expected = '${AO_CONFIG_FILE:-'.$result['directory'].'/agent-orchestrator.yaml}';

    expect($result['volume']['source'])->toBe($expected)
        ->and($result['storages']->pluck('fs_path')->all())->toBe([$expected]);
})->with(['service', 'application']);

it('keeps the volume name of a long-form named volume with a ${VAR:-default} source', function (string $kind) {
    $result = parseLongBind($kind, <<<'YAML'
services:
  probe:
    image: alpine:3.22
    volumes:
      - type: volume
        source: '${DATA_VOLUME:-pgdata}'
        target: /fixture
YAML);

    expect($result['volume']['source'])->toEndWith('_data-volume-pgdata');
})->with(['service', 'application']);

it('rejects an unsafe value for a ${VAR:-default} long-form bind source', function (string $kind) {
    parseLongBind($kind, longBindCompose("'\${AO_CONFIG_FILE:-./agent-orchestrator.yaml}'", LONG_BIND_READ_ONLY_OPTIONS), ['AO_CONFIG_FILE' => '/opt/x;touch /tmp/pwned']);
})->with(['service', 'application'])->throws(Exception::class, 'the value of AO_CONFIG_FILE is not a safe path');

it('rejects a long-form bind source with a variable that has no value', function (string $kind) {
    parseLongBind($kind, longBindCompose("'/volumes/\${STAGE}/data'", LONG_BIND_READ_ONLY_OPTIONS));
})->with(['service', 'application'])->throws(Exception::class, 'uses the variable STAGE, which has no value');

it('accepts a long-form bind source with a variable that the resource sets', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose("'/volumes/\${STAGE}/data'", LONG_BIND_READ_ONLY_OPTIONS), ['STAGE' => 'production']);

    expect($result['volume']['source'])->toBe('/volumes/${STAGE}/data');
})->with(['service', 'application']);

it('keeps a ${VAR:-default} long-form bind source for Docker Compose when the resource sets its variable', function (string $kind, string $value) {
    $source = '${AO_CONFIG_FILE:-./agent-orchestrator.yaml}';
    $result = parseLongBind($kind, longBindCompose("'{$source}'", LONG_BIND_READ_ONLY_OPTIONS), ['BASE_DIR' => '/srv', 'AO_CONFIG_FILE' => $value]);

    // The relative default points to the resource directory, like a relative source without a variable.
    expect($result['volume']['source'])->toStartWith('${AO_CONFIG_FILE:-'.base_configuration_dir().'/')
        ->and($result['volume']['source'])->toEndWith('/agent-orchestrator.yaml}');
})->with(['service', 'application'])->with([
    'absolute value' => ['/opt/ao-custom.yaml'],
    'relative value' => ['./custom.yaml'],
    'empty value' => [''],
    'braced variable reference' => ['${BASE_DIR}/ao.yaml'],
    'variable reference' => ['$BASE_DIR/ao.yaml'],
    'vault reference' => ['{{vault.AO_CONFIG_FILE}}'],
]);

it('keeps the literal host path that an older version saved for a ${VAR:-default} long-form bind source', function (string $kind) {
    $compose = longBindCompose("'\${AO_CONFIG_FILE:-./agent-orchestrator.yaml}'", LONG_BIND_READ_ONLY_OPTIONS);
    $first = parseLongBind($kind, $compose);
    $storage = $first['storages']->first();
    $savedPath = $first['directory'].'/agent-orchestrator.yaml';
    $storage->update(['fs_path' => $savedPath]);

    $owner = $storage->resource;
    $resource = $kind === 'service' ? $owner->service : $owner;
    $resource->environment_variables()->create(['key' => 'AO_CONFIG_FILE', 'value' => '/opt/ao-custom.yaml']);
    $parsed = ($kind === 'service' ? serviceParser($resource->fresh()) : applicationParser($resource->fresh()))->toArray();

    expect($parsed['services']['probe']['volumes'][0]['source'])->toBe($savedPath)
        ->and($storage->fresh()->fs_path)->toBe($savedPath)
        ->and($storage->fresh()->variable_fs_path)->toBe('${AO_CONFIG_FILE:-'.$first['directory'].'/agent-orchestrator.yaml}');
})->with(['service', 'application']);

it('moves a mode suffix from the target of a long-form bind to read_only', function (string $kind, string $mode, bool $readOnly) {
    $result = parseLongBind($kind, <<<YAML
services:
  probe:
    image: alpine:3.22
    volumes:
      - type: bind
        source: ./data/users.yml
        target: /fixture:{$mode}
        content: 'users: {}'
YAML);

    expect($result['volume']['target'])->toBe('/fixture')
        ->and($result['volume']['read_only'])->toBe($readOnly);
})->with(['service', 'application'])->with([
    'read-only' => ['ro', true],
    'read-write' => ['rw', false],
]);

it('keeps a long-form bind with is_directory false as a file', function (string $kind, string $key) {
    $result = parseLongBind($kind, longBindCompose('./config/prometheus.yml', "        {$key}: false"));

    expect($result['storages'])->toHaveCount(1)
        ->and($result['storages']->first()->is_directory)->toBeFalse()
        ->and($result['storages']->first()->content)->toBeNull();
})->with(['service', 'application'])->with(['is_directory', 'isDirectory']);

it('treats a long-form bind without is_directory or content as a directory', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose('./data', LONG_BIND_READ_ONLY_OPTIONS));

    expect($result['storages']->first()->is_directory)->toBeTrue();
})->with(['service', 'application']);

it('keeps the stored type of an existing bind storage when the Compose file sets is_directory false', function (string $kind) {
    $first = parseLongBind($kind, longBindCompose('./config/prometheus.yml', LONG_BIND_READ_ONLY_OPTIONS));
    $storage = $first['storages']->first();
    expect($storage->is_directory)->toBeTrue();

    $owner = $storage->resource;
    $resource = $kind === 'service' ? $owner->service : $owner;
    $resource->update(['docker_compose_raw' => longBindCompose('./config/prometheus.yml', '        is_directory: false')]);
    $kind === 'service' ? serviceParser($resource->fresh()) : applicationParser($resource->fresh());

    expect($storage->fresh()->is_directory)->toBeTrue();
})->with(['service', 'application']);

/**
 * Saves a new Compose file or new variables on the resource of a storage and parses it again.
 *
 * @param  array<string, string>  $variables
 * @return array{source: string, paths: list<string>}
 */
function reparseLongBind(string $kind, mixed $owner, ?string $compose = null, array $variables = []): array
{
    $resource = $kind === 'service' ? $owner->service : $owner;
    if ($compose !== null) {
        $resource->update(['docker_compose_raw' => $compose]);
    }
    foreach ($variables as $key => $value) {
        $resource->environment_variables()->create(['key' => $key, 'value' => $value]);
    }
    $parsed = $kind === 'service' ? serviceParser($resource->fresh()) : applicationParser($resource->fresh());
    $volume = $parsed->toArray()['services']['probe']['volumes'][0];

    return [
        'source' => is_array($volume) ? $volume['source'] : str($volume)->before(':/fixture')->value(),
        'paths' => $owner->fileStorages()->where('mount_path', '/fixture')->pluck('fs_path')->all(),
    ];
}

it('uses the value that the resource sets for a ${VAR} long-form bind source', function (string $kind, string $source, string $value, string $expected) {
    $result = parseLongBind($kind, longBindCompose("'{$source}'", LONG_BIND_READ_ONLY_OPTIONS), ['UPLOAD_PATH' => $value]);
    $expected = str_replace('{directory}', $result['directory'], $expected);

    expect($result['volume']['source'])->toBe($expected)
        ->and($result['storages']->pluck('fs_path')->all())->toBe([$expected]);
})->with(['service', 'application'])->with([
    'absolute value' => ['${UPLOAD_PATH}', '/home/ubuntu/yt-manager/upload', '/home/ubuntu/yt-manager/upload'],
    'relative value' => ['${UPLOAD_PATH}', './upload', '{directory}/upload'],
    'path after the variable' => ['${UPLOAD_PATH}/images', '/home/ubuntu/upload', '/home/ubuntu/upload/images'],
    'path after a value with a slash at the end' => ['${UPLOAD_PATH}/images', '/home/ubuntu/upload/', '/home/ubuntu/upload/images'],
    'variable without braces' => ['$UPLOAD_PATH', '/home/ubuntu/upload', '/home/ubuntu/upload'],
    'path after a variable without braces' => ['$UPLOAD_PATH/images', '/home/ubuntu/upload', '/home/ubuntu/upload/images'],
]);

it('keeps a ${VAR} long-form bind source for Docker Compose when Coolify cannot use the value', function (string $kind, array $variables) {
    $result = parseLongBind($kind, longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS), $variables);

    expect($result['volume']['source'])->toBe('${UPLOAD_PATH}');
})->with(['service', 'application'])->with([
    'no variable' => [[]],
    'variable reference' => [['UPLOAD_PATH' => '$BASE_DIR/upload']],
    'vault reference' => [['UPLOAD_PATH' => '{{vault.UPLOAD_PATH}}']],
    'home directory of the SSH user' => [['UPLOAD_PATH' => '~/upload']],
    'hidden directory without ./' => [['UPLOAD_PATH' => '.upload']],
    'path that Coolify refuses' => [['UPLOAD_PATH' => '/mnt/R&D']],
]);

it('moves the storage with the name of the variable to the host path, with its backup schedule', function (string $kind, string $compose) {
    $first = parseLongBind($kind, longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS));
    $storage = $first['storages']->sole();
    expect($storage->fs_path)->toBe('${UPLOAD_PATH}');
    $schedule = $storage->scheduledBackups()->create([
        'team_id' => $this->environment->project->team_id,
        'frequency' => 'daily',
    ]);

    $result = reparseLongBind($kind, $storage->resource, $compose, ['UPLOAD_PATH' => '/srv/upload']);

    expect($result)->toBe(['source' => '/srv/upload', 'paths' => ['/srv/upload']])
        ->and($schedule->fresh()->targetName())->toBe('/srv/upload');
})->with(['service', 'application'])->with([
    'long syntax' => [longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS)],
    'short syntax' => ["services:\n  probe:\n    image: alpine:3.22\n    volumes:\n      - '\${UPLOAD_PATH}:/fixture'\n"],
]);

it('removes the storage with the name of the variable when the storage of the host path exists', function (string $kind, string $compose) {
    $first = parseLongBind($kind, $compose, ['UPLOAD_PATH' => '/srv/upload']);
    $storage = $first['storages']->sole();
    $owner = $storage->resource;
    $owner->fileStorages()->firstOrCreate(['fs_path' => '${UPLOAD_PATH}', 'mount_path' => '/fixture'], ['is_directory' => true]);
    $owner->fileStorages()->create(['fs_path' => '/srv/other', 'mount_path' => '/fixture', 'is_directory' => true]);

    expect(reparseLongBind($kind, $owner)['paths'])->toEqualCanonicalizing(['/srv/upload', '/srv/other'])
        ->and($storage->fresh())->not->toBeNull();
})->with(['service', 'application'])->with([
    'long syntax' => [longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS)],
    'short syntax' => ["services:\n  probe:\n    image: alpine:3.22\n    volumes:\n      - '\${UPLOAD_PATH}:/fixture'\n"],
]);

it('names the variable when a directory backup has no resolved host path', function (string $kind) {
    $storage = parseLongBind($kind, longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS))['storages']->sole();
    $schedule = $storage->scheduledBackups()->create(['team_id' => $this->environment->project->team_id, 'frequency' => 'daily']);

    $schedule->sourcePath();
})->with(['service', 'application'])->throws(RuntimeException::class, 'Coolify cannot resolve the host path ${UPLOAD_PATH}');

it('backs up a relative bind source from the directory of the resource', function (string $kind) {
    $result = parseLongBind($kind, longBindCompose('data', LONG_BIND_READ_ONLY_OPTIONS));
    $schedule = $result['storages']->sole()->scheduledBackups()->create(['team_id' => $this->environment->project->team_id, 'frequency' => 'daily']);

    expect($schedule->sourcePath())->toBe($result['directory'].'/data');
})->with(['service', 'application']);

it('keeps the preview mount of a ${VAR} long-form bind for Docker Compose, so the data of an open preview does not move', function (string $source, string $value, string $fsPath, bool $hasSuffix, string $expected) {
    $first = parseLongBind('application', longBindCompose("'{$source}'", LONG_BIND_READ_ONLY_OPTIONS), ['UPLOAD_PATH' => $value]);
    $application = $first['storages']->sole()->resource;
    $application->fileStorages()->update(['is_preview_suffix_enabled' => $hasSuffix]);
    $application->environment_variables_preview()->firstOrCreate(['key' => 'UPLOAD_PATH'], ['value' => $value, 'is_preview' => true]);

    $services = applicationParser($application->fresh(), pull_request_id: 5)->toArray()['services'];

    expect(array_values($services)[0]['volumes'][0]['source'])->toBe($expected)
        ->and($application->fileStorages()->pluck('fs_path')->all())->toBe([str_replace('{directory}', $first['directory'], $fsPath)]);
})->with([
    'absolute value' => ['${UPLOAD_PATH}', '/srv/upload', '/srv/upload', true, '${UPLOAD_PATH}-pr-5'],
    'value with a slash at the end' => ['${UPLOAD_PATH}', '/srv/upload/', '/srv/upload', true, '${UPLOAD_PATH}-pr-5'],
    'relative value' => ['${UPLOAD_PATH}', './upload', '{directory}/upload', true, '${UPLOAD_PATH}-pr-5'],
    'path after the variable' => ['$UPLOAD_PATH/images', '/srv/upload', '/srv/upload/images', true, '$UPLOAD_PATH/images-pr-5'],
    'PR suffix off' => ['${UPLOAD_PATH}', './upload', '{directory}/upload', false, '${UPLOAD_PATH}'],
]);

it('mounts the file that Coolify writes for a preview of a ${VAR} long-form bind with content', function () {
    $first = parseLongBind('application', longBindCompose("'\${CONFIG_PATH}'", "        content: 'users: {}'"), ['CONFIG_PATH' => './users.yml']);
    $storage = $first['storages']->sole();
    $storage->resource->environment_variables_preview()->firstOrCreate(['key' => 'CONFIG_PATH'], ['value' => './users.yml', 'is_preview' => true]);

    $services = applicationParser($storage->resource->fresh(), pull_request_id: 5)->toArray()['services'];

    expect(array_values($services)[0]['volumes'][0]['source'])->toBe($first['directory'].'/users.yml-pr-5')
        ->and($storage->fresh()->forPullRequest(5)->contentPathOnServer())->toBe($first['directory'].'/users.yml-pr-5');
});

it('does not give the storage of the application to a preview whose variable has another value', function (string $previewValue, string $compose) {
    $first = parseLongBind('application', longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS));
    $storage = $first['storages']->sole();
    $application = $storage->resource;
    $schedule = $storage->scheduledBackups()->create(['team_id' => $this->environment->project->team_id, 'frequency' => 'daily']);
    $application->update(['docker_compose_raw' => $compose]);
    $application->environment_variables()->create(['key' => 'UPLOAD_PATH', 'value' => '/srv/upload']);
    $application->environment_variables_preview()->updateOrCreate(['key' => 'UPLOAD_PATH', 'is_preview' => true], ['value' => $previewValue]);

    applicationParser($application->fresh(), pull_request_id: 5);
    applicationParser($application->fresh());

    expect($schedule->fresh()->targetName())->toBe('/srv/upload');
})->with([
    'same value' => ['/srv/upload'],
    'other value' => ['/srv/preview-upload'],
])->with([
    'long syntax' => [longBindCompose("'\${UPLOAD_PATH}'", LONG_BIND_READ_ONLY_OPTIONS)],
    'short syntax' => ["services:\n  probe:\n    image: alpine:3.22\n    volumes:\n      - '\${UPLOAD_PATH}:/fixture'\n"],
]);

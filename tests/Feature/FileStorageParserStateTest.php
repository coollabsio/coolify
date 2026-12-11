<?php

use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\LocalFileVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

const TWO_FILE_COMPOSE = <<<'YAML'
services:
  app:
    image: nginx:latest
    volumes:
      - ./wg_config.conf:/app/ps/wg0.conf
      - ./override_trays.json:/app/ps/override_tray.json
YAML;

const DATA_DIR_COMPOSE = <<<'YAML'
services:
  app:
    image: nginx:latest
    volumes:
      - ./data:/app/data
YAML;

const SIBLING_FILE_COMPOSE = <<<'YAML'
services:
  first:
    image: nginx:latest
    volumes:
      - ./first.conf:/etc/nginx/conf.d/default.conf:ro
  second:
    image: nginx:latest
    volumes:
      - ./second.conf:/etc/nginx/conf.d/default.conf
YAML;

beforeEach(function () {
    Bus::fake();

    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->destination = $destination;
    $this->environment = $environment;
});

function makeComposeApplication(string $dockerComposeRaw): Application
{
    return Application::factory()->create([
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => $dockerComposeRaw,
    ]);
}

/**
 * @return array{0: Service, 1: ServiceApplication}
 */
function makeComposeService(string $dockerComposeRaw): array
{
    $service = Service::factory()->create([
        'environment_id' => test()->environment->id,
        'server_id' => test()->destination->server_id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
        'docker_compose_raw' => $dockerComposeRaw,
    ]);

    $serviceApplication = ServiceApplication::create([
        'name' => 'app',
        'service_id' => $service->id,
    ]);

    return [$service, $serviceApplication];
}

function seedFileVolume($resource, string $baseDir, string $fileName, string $mountPath, string $content): void
{
    LocalFileVolume::create([
        'fs_path' => "{$baseDir}/{$fileName}",
        'mount_path' => $mountPath,
        'content' => $content,
        'is_directory' => false,
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);
}

it('preserves comments in a service source Compose when parsing', function () {
    $source = "# Service notes\nservices:\n  app:\n    # Keep this image note\n    image: nginx:latest # pinned by operator\n";
    [$service] = makeComposeService($source);

    serviceParser($service);

    expect($service->fresh()->docker_compose_raw)->toBe($source)
        ->and($service->fresh()->docker_compose)->toContain('services:');
});

it('preserves comments in an application source Compose when parsing', function () {
    $source = "# Application notes\nservices:\n  app:\n    # Keep this image note\n    image: nginx:latest # pinned by operator\n";
    $application = makeComposeApplication($source);

    applicationParser($application);

    expect($application->fresh()->docker_compose_raw)->toBe($source)
        ->and($application->fresh()->docker_compose)->toContain('services:');
});

it('removes one-time volume fields without losing service source comments', function () {
    $source = "# Service note\nservices:\n  app:\n    image: nginx:latest # Image note\n    command: |\n      volumes:\n        - type: bind\n          content: keep-this-command\n    volumes:\n      # Volume note\n      - type: bind\n        source: ./config.txt\n        target: /app/config.txt\n        content: |\n          first line\n          second line\n        isDirectory: false\n        # After content\n";
    [$service] = makeComposeService($source);

    serviceParser($service);

    expect($service->fresh()->docker_compose_raw)->toBe("# Service note\nservices:\n  app:\n    image: nginx:latest # Image note\n    command: |\n      volumes:\n        - type: bind\n          content: keep-this-command\n    volumes:\n      # Volume note\n      - type: bind\n        source: ./config.txt\n        target: /app/config.txt\n        # After content\n");
});

it('removes one-time volume fields without losing application source comments', function () {
    $source = "# Application note\nservices:\n  app:\n    image: nginx:latest # Image note\n    volumes:\n      - type: bind\n        source: ./config.txt\n        target: /app/config.txt\n        content: initial\n        is_directory: false\n        # After content\n";
    $application = makeComposeApplication($source);

    applicationParser($application);

    expect($application->fresh()->docker_compose_raw)->toBe("# Application note\nservices:\n  app:\n    image: nginx:latest # Image note\n    volumes:\n      - type: bind\n        source: ./config.txt\n        target: /app/config.txt\n        # After content\n");
});

it('keeps valid Compose when one-time fields use flow syntax', function () {
    $source = "# Flow-style volume\nservices:\n  app:\n    image: nginx:latest\n    volumes: [{type: bind, source: ./config.txt, target: /app/config.txt, content: initial}]\n";
    $cleanedYaml = Yaml::parse($source);
    unset($cleanedYaml['services']['app']['volumes'][0]['content']);

    $cleanedSource = removeComposeVolumeFieldsPreservingComments($source, $cleanedYaml, ['content']);

    expect(Yaml::parse($cleanedSource))->toBe($cleanedYaml)
        ->and($cleanedSource)->not->toContain('content: initial');
});

it('rejects unsafe array source defaults in the application parser', function (string $source) {
    $application = makeComposeApplication("services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: '".$source."'\n        target: /app/data\n");

    expect(fn () => applicationParser($application))->toThrow(Exception::class, 'Invalid Docker volume definition');
})->with(['${DATA:-/tmp/evil`id`}', '${DATA:-/tmp/evil$(id)}', '${DATA:-/tmp/evil;id}']);

it('rejects unsafe array source defaults in the service parser', function (string $source) {
    [$service] = makeComposeService("services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: '".$source."'\n        target: /app/data\n");

    expect(fn () => serviceParser($service))->toThrow(Exception::class, 'Invalid Docker volume definition');
})->with(['${DATA:-/tmp/evil`id`}', '${DATA:-/tmp/evil$(id)}', '${DATA:-/tmp/evil;id}']);

it('keeps safe array source expressions in both parsers', function (string $source) {
    $compose = "services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: '".$source."'\n        target: /app/data\n";
    $application = makeComposeApplication($compose);
    [$service] = makeComposeService($compose);

    expect(fn () => applicationParser($application))->not->toThrow(Exception::class)
        ->and(fn () => serviceParser($service))->not->toThrow(Exception::class);
})->with(['${DATA}', '${DATA}/config', '${DATA}//config', '${DATA:-/srv/app/data}', '/srv/$HOME/config.yml', '$HOME/$FILE', '${DATA:-/srv/$HOME/config.yml}']);

it('keeps unsupported array source forms rejected in both parsers', function (string $source) {
    $compose = "services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: '".$source."'\n        target: /app/data\n";
    $application = makeComposeApplication($compose);
    [$service] = makeComposeService($compose);

    expect(fn () => applicationParser($application))->toThrow(Exception::class, 'Invalid Docker volume definition')
        ->and(fn () => serviceParser($service))->toThrow(Exception::class, 'Invalid Docker volume definition');
})->with(['${DATA:+/srv/app}', '${DATA:-${HOME}/config.yml}', '${DATA:-/srv/app}/file', '${DATA:?missing}', '${DATA?missing}', '${DATA-/srv/app}', '${DATA+/srv/app}']);

it('preserves existing application file volume content when reparsing compose bind mounts', function () {
    $application = makeComposeApplication(TWO_FILE_COMPOSE);
    $baseDir = application_configuration_dir()."/{$application->uuid}";

    seedFileVolume($application, $baseDir, 'wg_config.conf', '/app/ps/wg0.conf', 'test-conf');
    seedFileVolume($application, $baseDir, 'override_trays.json', '/app/ps/override_tray.json', '0');

    applicationParser($application);

    $fileVolume = $application->fileStorages()->where('mount_path', '/app/ps/override_tray.json')->first();

    expect($fileVolume->content)->toBe('0')
        ->and($fileVolume->is_directory)->toBeFalse();
});

it('keeps the content of an unprefixed long-form bind source when reparsing', function () {
    $application = makeComposeApplication("services:\n  app:\n    image: nginx:latest\n    volumes:\n      - type: bind\n        source: config/nginx.conf\n        target: /etc/nginx/nginx.conf\n        content: initial\n");

    applicationParser($application);
    applicationParser($application->fresh());

    $fileVolume = $application->fileStorages()->where('mount_path', '/etc/nginx/nginx.conf')->sole();

    expect($fileVolume->content)->toBe('initial')
        ->and($fileVolume->is_directory)->toBeFalse();
});

it('preserves configuration for sibling application file mounts sharing a target', function () {
    $application = makeComposeApplication(SIBLING_FILE_COMPOSE);
    $baseDir = application_configuration_dir()."/{$application->uuid}";
    $mountPath = '/etc/nginx/conf.d/default.conf';

    seedFileVolume($application, $baseDir, 'first.conf', $mountPath, 'first content');
    seedFileVolume($application, $baseDir, 'second.conf', $mountPath, 'second content');

    applicationParser($application);

    $volumes = $application->fileStorages()
        ->where('mount_path', $mountPath)
        ->reorder('fs_path')
        ->get();

    expect($volumes)->toHaveCount(2)
        ->and($volumes->pluck('content')->all())->toBe(['first content', 'second content'])
        ->and($volumes->every(fn (LocalFileVolume $volume) => ! $volume->is_directory))->toBeTrue()
        ->and($volumes->every(fn (LocalFileVolume $volume) => $volume->fs_path_hash === hash('sha256', $volume->fs_path)))->toBeTrue()
        ->and($volumes[0]->isReadOnlyVolume())->toBeTrue()
        ->and($volumes[1]->isReadOnlyVolume())->toBeFalse();
});

it('adds the missing sibling row and keeps the saved row of an existing application', function () {
    $application = makeComposeApplication(SIBLING_FILE_COMPOSE);
    $baseDir = application_configuration_dir()."/{$application->uuid}";
    $mountPath = '/etc/nginx/conf.d/default.conf';

    // An earlier version kept one row for each mount path: the row of the last service.
    seedFileVolume($application, $baseDir, 'second.conf', $mountPath, 'second content');

    $parsedCompose = applicationParser($application);

    $volumes = $application->fileStorages()->where('mount_path', $mountPath)->reorder('fs_path')->get();

    expect($volumes)->toHaveCount(2)
        ->and($volumes[0]->fs_path)->toBe("{$baseDir}/first.conf")
        ->and($volumes[0]->content)->toBeNull()
        ->and($volumes[1]->content)->toBe('second content')
        ->and($volumes[1]->is_directory)->toBeFalse()
        ->and(data_get($parsedCompose, 'services.first.volumes'))->toContain("{$baseDir}/first.conf:{$mountPath}:ro")
        ->and(data_get($parsedCompose, 'services.second.volumes'))->toContain("{$baseDir}/second.conf:{$mountPath}");
    Bus::assertDispatched(ServerStorageSaveJob::class);
});

it('moves the storage of an application mount to its new host path with its content', function () {
    $application = makeComposeApplication(SIBLING_FILE_COMPOSE);
    $baseDir = application_configuration_dir()."/{$application->uuid}";
    $mountPath = '/etc/nginx/conf.d/default.conf';
    seedFileVolume($application, $baseDir, 'first.conf', $mountPath, 'first content');
    seedFileVolume($application, $baseDir, 'second.conf', $mountPath, 'second content');

    $application->docker_compose_raw = str_replace('./first.conf', './renamed.conf', SIBLING_FILE_COMPOSE);
    applicationParser($application);

    expect($application->fileStorages()->where('mount_path', $mountPath)->reorder('fs_path')->get()
        ->map(fn (LocalFileVolume $storage): array => ['fs_path' => $storage->fs_path, 'content' => $storage->content, 'is_directory' => $storage->is_directory])
        ->all())
        ->toBe([
            ['fs_path' => "{$baseDir}/renamed.conf", 'content' => 'first content', 'is_directory' => false],
            ['fs_path' => "{$baseDir}/second.conf", 'content' => 'second content', 'is_directory' => false],
        ]);
});

it('moves the storage of a service mount to its new host path with its content', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);
    $baseDir = service_configuration_dir()."/{$service->uuid}";
    seedFileVolume($serviceApplication, $baseDir, 'wg_config.conf', '/app/ps/wg0.conf', 'test-conf');

    $service->docker_compose_raw = str_replace('./wg_config.conf', './wg_renamed.conf', TWO_FILE_COMPOSE);
    serviceParser($service);

    $storages = $serviceApplication->fileStorages()->where('mount_path', '/app/ps/wg0.conf')->get();
    expect($storages)->toHaveCount(1)
        ->and($storages[0]->fs_path)->toBe("{$baseDir}/wg_renamed.conf")
        ->and($storages[0]->content)->toBe('test-conf');
});

it('keeps existing application file volumes as files when content is empty', function () {
    $application = makeComposeApplication(TWO_FILE_COMPOSE);
    $baseDir = application_configuration_dir()."/{$application->uuid}";

    seedFileVolume($application, $baseDir, 'wg_config.conf', '/app/ps/wg0.conf', 'test-conf');
    seedFileVolume($application, $baseDir, 'override_trays.json', '/app/ps/override_tray.json', '');

    applicationParser($application);

    $fileVolume = $application->fileStorages()->where('mount_path', '/app/ps/override_tray.json')->first();

    expect($fileVolume->content)->toBe('')
        ->and($fileVolume->is_directory)->toBeFalse();
});

it('defaults new application bind mounts to directories', function () {
    $application = makeComposeApplication(DATA_DIR_COMPOSE);

    applicationParser($application);

    $fileVolume = $application->fileStorages()->where('mount_path', '/app/data')->first();

    expect($fileVolume->content)->toBeNull()
        ->and($fileVolume->is_directory)->toBeTrue();
});

it('preserves existing service file volume content when reparsing compose bind mounts', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);
    $baseDir = service_configuration_dir()."/{$service->uuid}";

    seedFileVolume($serviceApplication, $baseDir, 'wg_config.conf', '/app/ps/wg0.conf', 'test-conf');
    seedFileVolume($serviceApplication, $baseDir, 'override_trays.json', '/app/ps/override_tray.json', '0');

    serviceParser($service);

    $fileVolume = $serviceApplication->fileStorages()->where('mount_path', '/app/ps/override_tray.json')->first();

    expect($fileVolume->content)->toBe('0')
        ->and($fileVolume->is_directory)->toBeFalse();
});

it('keeps existing service file volumes as files when content is empty', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);
    $baseDir = service_configuration_dir()."/{$service->uuid}";

    seedFileVolume($serviceApplication, $baseDir, 'wg_config.conf', '/app/ps/wg0.conf', 'test-conf');
    seedFileVolume($serviceApplication, $baseDir, 'override_trays.json', '/app/ps/override_tray.json', '');

    serviceParser($service);

    $fileVolume = $serviceApplication->fileStorages()->where('mount_path', '/app/ps/override_tray.json')->first();

    expect($fileVolume->content)->toBe('')
        ->and($fileVolume->is_directory)->toBeFalse();
});

it('defaults new service bind mounts to directories', function () {
    [$service, $serviceApplication] = makeComposeService(DATA_DIR_COMPOSE);

    serviceParser($service);

    $fileVolume = $serviceApplication->fileStorages()->where('mount_path', '/app/data')->first();

    expect($fileVolume->content)->toBeNull()
        ->and($fileVolume->is_directory)->toBeTrue();
});

it('queues a new application mount once without loading its service relation', function () {
    $application = makeComposeApplication(DATA_DIR_COMPOSE);

    applicationParser($application);
    applicationParser($application);

    Bus::assertDispatchedTimes(ServerStorageSaveJob::class, 1);
    Bus::assertDispatched(ServerStorageSaveJob::class, function (ServerStorageSaveJob $job): bool {
        return ! $job->localFileVolume->relationLoaded('service') && $job->afterCommit === true;
    });
});

it('queues a new service mount once without loading its service relation', function () {
    [$service] = makeComposeService(DATA_DIR_COMPOSE);

    serviceParser($service);
    serviceParser($service);

    Bus::assertDispatchedTimes(ServerStorageSaveJob::class, 1);
    Bus::assertDispatched(ServerStorageSaveJob::class, function (ServerStorageSaveJob $job): bool {
        return ! $job->localFileVolume->relationLoaded('service') && $job->afterCommit === true;
    });
});

it('marks an application file mount that the Compose file does not mount anymore as detached', function () {
    $application = makeComposeApplication(TWO_FILE_COMPOSE);
    $manual = LocalFileVolume::create([
        'fs_path' => application_configuration_dir()."/{$application->uuid}/manual.conf",
        'mount_path' => '/app/manual.conf',
        'is_directory' => false,
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
    ]);

    applicationParser($application);
    $application->update(['docker_compose_raw' => "services:\n  app:\n    image: nginx:latest\n    volumes:\n      - ./wg_config.conf:/app/ps/wg0.conf\n"]);
    applicationParser($application->fresh());

    $statuses = $application->fileStorages()->pluck('compose_status', 'mount_path');
    expect($statuses->all())->toBe([
        '/app/manual.conf' => null,
        '/app/ps/wg0.conf' => LocalFileVolume::COMPOSE_STATUS_ACTIVE,
        '/app/ps/override_tray.json' => LocalFileVolume::COMPOSE_STATUS_DETACHED,
    ])->and($manual->fresh()->compose_status)->toBeNull();

    $application->update(['docker_compose_raw' => TWO_FILE_COMPOSE]);
    applicationParser($application->fresh());

    expect($application->fileStorages()->where('mount_path', '/app/ps/override_tray.json')->value('compose_status'))
        ->toBe(LocalFileVolume::COMPOSE_STATUS_ACTIVE);
});

it('keeps the file mount statuses when the application Compose file is not valid', function () {
    $application = makeComposeApplication(TWO_FILE_COMPOSE);
    applicationParser($application);

    $application->update(['docker_compose_raw' => "services: [\n"]);
    applicationParser($application->fresh());

    expect($application->fileStorages()->pluck('compose_status')->unique()->all())
        ->toBe([LocalFileVolume::COMPOSE_STATUS_ACTIVE]);
});

it('marks a service file mount that the Compose file does not mount anymore as detached', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);

    serviceParser($service);
    $service->update(['docker_compose_raw' => "services:\n  app:\n    image: nginx:latest\n"]);
    serviceParser($service->fresh());

    expect($serviceApplication->fileStorages()->pluck('compose_status')->unique()->all())
        ->toBe([LocalFileVolume::COMPOSE_STATUS_DETACHED]);
});

it('marks the file mounts of a service part that the Compose file does not have anymore as detached', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);

    serviceParser($service);
    $service->update(['docker_compose_raw' => "services:\n  other:\n    image: nginx:latest\n"]);
    serviceParser($service->fresh());

    expect($serviceApplication->fresh()->is_removed_from_compose)->toBeTrue()
        ->and($serviceApplication->fileStorages()->pluck('compose_status')->unique()->all())
        ->toBe([LocalFileVolume::COMPOSE_STATUS_DETACHED]);
});

it('changes nothing but the status when an application from before the upgrade redeploys', function () {
    $application = makeComposeApplication(TWO_FILE_COMPOSE);
    $before = applicationParser($application)->toArray();
    // Rows saved before the upgrade have no status, and a removed mount can still have a row.
    $application->fileStorages()->update(['compose_status' => null]);
    seedFileVolume($application, application_configuration_dir()."/{$application->uuid}", 'old.conf', '/app/old.conf', 'old');
    $orphan = $application->fileStorages()->where('mount_path', '/app/old.conf')->first();
    $rows = fn () => $application->fileStorages()->orderBy('id')->get(['id', 'fs_path', 'mount_path', 'content', 'is_directory'])->toArray();
    $rowsBefore = $rows();

    expect(applicationParser($application->fresh())->toArray())->toBe($before)
        ->and(applicationParser($application->fresh())->toArray())->toBe($before)
        ->and($rows())->toBe($rowsBefore)
        ->and($application->fileStorages()->pluck('compose_status', 'mount_path')->all())->toBe([
            '/app/ps/wg0.conf' => LocalFileVolume::COMPOSE_STATUS_ACTIVE,
            '/app/ps/override_tray.json' => LocalFileVolume::COMPOSE_STATUS_ACTIVE,
            '/app/old.conf' => null,
        ])
        ->and($orphan->fresh()->is_detached_from_compose)->toBeFalse();
});

it('changes nothing but the status when a service from before the upgrade redeploys', function () {
    [$service, $serviceApplication] = makeComposeService(TWO_FILE_COMPOSE);
    serviceParser($service);
    $before = $service->fresh()->docker_compose;
    $serviceApplication->fileStorages()->update(['compose_status' => null]);
    seedFileVolume($serviceApplication, base_configuration_dir()."/services/{$service->uuid}", 'old.conf', '/app/old.conf', 'old');
    $orphan = $serviceApplication->fileStorages()->where('mount_path', '/app/old.conf')->first();
    $rows = fn () => $serviceApplication->fileStorages()->orderBy('id')->get(['id', 'fs_path', 'mount_path', 'content', 'is_directory'])->toArray();
    $rowsBefore = $rows();

    serviceParser($service->fresh());

    expect($service->fresh()->docker_compose)->toBe($before)
        ->and($rows())->toBe($rowsBefore)
        ->and($serviceApplication->fileStorages()->where('compose_status', LocalFileVolume::COMPOSE_STATUS_ACTIVE)->count())->toBe(2)
        ->and($orphan->fresh()->compose_status)->toBeNull();
});

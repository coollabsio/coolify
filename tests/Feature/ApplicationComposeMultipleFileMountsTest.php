<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake();
    InstanceSettings::updateOrCreate(['id' => 0]);
});

function makeFileMountApplication(): Application
{
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    return Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
    ]);
}

it('dedupes when both fs_path and mount_path are identical', function () {
    $application = makeFileMountApplication();
    $resourceId = $application->id;
    $resourceType = Application::class;
    $fsPath = application_configuration_dir()."/{$application->uuid}/shared.html";

    for ($i = 0; $i < 2; $i++) {
        LocalFileVolume::updateOrCreate(
            [
                'fs_path' => $fsPath,
                'mount_path' => '/usr/share/nginx/html/index.html',
                'resource_id' => $resourceId,
                'resource_type' => $resourceType,
            ],
            [
                'fs_path' => $fsPath,
                'mount_path' => '/usr/share/nginx/html/index.html',
                'is_directory' => false,
                'resource_id' => $resourceId,
                'resource_type' => $resourceType,
            ]
        );
    }

    $count = LocalFileVolume::query()
        ->where('resource_id', $resourceId)
        ->where('resource_type', $resourceType)
        ->where('mount_path', '/usr/share/nginx/html/index.html')
        ->count();

    expect($count)->toBe(1);
});

it('stores sibling file mounts with different host paths and the same container path', function () {
    $application = makeFileMountApplication();
    $resourceId = $application->id;
    $baseDir = application_configuration_dir()."/{$application->uuid}";
    $mountPath = '/usr/share/nginx/html/index.html';

    foreach (['index1.html', 'index2.html'] as $fileName) {
        LocalFileVolume::updateOrCreate(
            [
                'fs_path' => "{$baseDir}/{$fileName}",
                'mount_path' => $mountPath,
                'resource_id' => $resourceId,
                'resource_type' => Application::class,
            ],
            [
                'is_directory' => false,
            ]
        );
    }

    expect(LocalFileVolume::query()
        ->where('resource_id', $resourceId)
        ->where('resource_type', Application::class)
        ->where('mount_path', $mountPath)
        ->get(['fs_path', 'fs_path_hash'])
        ->each(fn (LocalFileVolume $volume) => expect($volume->fs_path_hash)
            ->toBe(hash('sha256', $volume->fs_path)))
        ->pluck('fs_path')
        ->all())->toEqualCanonicalizing([
            "{$baseDir}/index1.html",
            "{$baseDir}/index2.html",
        ]);
});

it('finds existing file mount configuration by source and target', function () {
    $application = makeFileMountApplication();

    foreach (['first', 'second'] as $name) {
        $volume = new LocalFileVolume([
            'fs_path' => base_configuration_dir()."/applications/{$application->uuid}/{$name}.html",
            'mount_path' => '/usr/share/nginx/html/index.html',
            'content' => "{$name} content",
            'is_directory' => false,
        ]);
        $volume->resource_type = Application::class;
        $volume->resource_id = $application->id;
        $volume->save();
    }

    $found = findLocalFileVolumeConfig(
        $application,
        str('./second.html'),
        str('/usr/share/nginx/html/index.html'),
    );

    expect($found?->fs_path)->toEndWith('/second.html')
        ->and($found?->content)->toBe('second content');
});

function makeReadOnlyVolumeFixture(string $compose, string $fsPath, string $mountPath, ?string $appUuid = 'test-app-uuid'): LocalFileVolume
{
    $app = new Application([
        'uuid' => $appUuid,
        'docker_compose_raw' => $compose,
    ]);
    $app->id = 1;

    $vol = new LocalFileVolume([
        'fs_path' => $fsPath,
        'mount_path' => $mountPath,
    ]);
    $vol->resource_type = Application::class;
    $vol->resource_id = $app->id;
    $vol->setRelation('service', $app);

    return $vol;
}

it('isReadOnlyVolume returns true for an Application compose row when its volume is :ro', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index1.html:/usr/share/nginx/html/index.html:ro'
  web2:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index2.html:/usr/share/nginx/html/index.html:ro'
YAML;

    $vol1 = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index1.html', '/usr/share/nginx/html/index.html');
    $vol2 = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index2.html', '/usr/share/nginx/html/index.html');

    expect($vol1->isReadOnlyVolume())->toBeTrue();
    expect($vol2->isReadOnlyVolume())->toBeTrue();
});

it('isReadOnlyVolume returns false when compose volume has no :ro flag', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index1.html:/usr/share/nginx/html/index.html'
YAML;

    $vol = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index1.html', '/usr/share/nginx/html/index.html');

    expect($vol->isReadOnlyVolume())->toBeFalse();
});

it('isReadOnlyVolume detects ro in comma-delimited short syntax options', function () {
    $compose = <<<'YAML'
services:
  web:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index.html:/usr/share/nginx/html/index.html:ro,z'
YAML;

    $volume = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index.html', '/usr/share/nginx/html/index.html');

    expect($volume->isReadOnlyVolume())->toBeTrue();
});

it('isReadOnlyVolume preserves colons in environment variable defaults', function () {
    $compose = <<<'YAML'
services:
  database:
    image: 'postgres:alpine'
    volumes:
      - '${VOLUME_DB_PATH:-db}:/var/lib/data:ro'
YAML;

    $volume = makeReadOnlyVolumeFixture($compose, 'db', '/var/lib/data');

    expect($volume->isReadOnlyVolume())->toBeTrue();
});

it('isReadOnlyVolume disambiguates sibling rows with different :ro flags', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index1.html:/usr/share/nginx/html/index.html:ro'
  web2:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index2.html:/usr/share/nginx/html/index.html'
YAML;

    $volRo = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index1.html', '/usr/share/nginx/html/index.html');
    $volRw = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index2.html', '/usr/share/nginx/html/index.html');

    expect($volRo->isReadOnlyVolume())->toBeTrue();
    expect($volRw->isReadOnlyVolume())->toBeFalse();
});

it('isReadOnlyVolume handles long-form read_only: true', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - type: bind
        source: /data/coolify/test/data/index1.html
        target: /usr/share/nginx/html/index.html
        read_only: true
YAML;

    $vol = makeReadOnlyVolumeFixture($compose, '/data/coolify/test/data/index1.html', '/usr/share/nginx/html/index.html');

    expect($vol->isReadOnlyVolume())->toBeTrue();
});

it('isReadOnlyVolume resolves relative source paths via replaceLocalSource', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - './data/index1.html:/usr/share/nginx/html/index.html:ro'
YAML;

    $expectedFs = base_configuration_dir().'/applications/test-app-uuid/data/index1.html';
    $vol = makeReadOnlyVolumeFixture($compose, $expectedFs, '/usr/share/nginx/html/index.html');

    expect($vol->isReadOnlyVolume())->toBeTrue();
});

it('matches a legacy stored fs_path that keeps a middle .. segment', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - './nested/../config.conf:/config:ro'
YAML;

    $legacyFs = base_configuration_dir().'/applications/test-app-uuid/nested/../config.conf';
    $vol = makeReadOnlyVolumeFixture($compose, $legacyFs, '/config');

    expect($vol->isReadOnlyVolume())->toBeTrue()
        ->and($vol->isUsedInCompose($vol->service))->toBeTrue();
});

it('isReadOnlyVolume returns false when fs_path does not match any compose source', function () {
    $compose = <<<'YAML'
services:
  web1:
    image: 'nginx:alpine'
    volumes:
      - '/data/coolify/test/data/index1.html:/usr/share/nginx/html/index.html:ro'
YAML;

    $vol = makeReadOnlyVolumeFixture($compose, '/some/other/host/file.html', '/usr/share/nginx/html/index.html');

    expect($vol->isReadOnlyVolume())->toBeFalse();
});

it('isReadOnlyVolume resolves service relative paths from the services directory', function () {
    $service = new Service([
        'uuid' => 'test-service-uuid',
        'compose_parsing_version' => 4,
        'docker_compose_raw' => <<<'YAML'
services:
  web:
    image: 'nginx:alpine'
    volumes:
      - './data/index.html:/usr/share/nginx/html/index.html:ro'
YAML,
    ]);
    $service->id = 10;

    $application = new ServiceApplication(['name' => 'web']);
    $application->id = 11;
    $application->setRelation('service', $service);

    $volume = new LocalFileVolume([
        'fs_path' => base_configuration_dir().'/services/test-service-uuid/data/index.html',
        'mount_path' => '/usr/share/nginx/html/index.html',
    ]);
    $volume->resource_type = ServiceApplication::class;
    $volume->resource_id = $application->id;
    $volume->setRelation('service', $application);

    expect($volume->isReadOnlyVolume())->toBeTrue();
});

it('updateOrCreate lookup arrays in parsers.php include fs_path', function () {
    $parsers = file_get_contents(__DIR__.'/../../bootstrap/helpers/parsers.php');

    preg_match_all(
        '/LocalFileVolume::updateOrCreate\s*\(\s*(\[[^\]]+\])/m',
        $parsers,
        $matches
    );

    expect(count($matches[1]))->toBeGreaterThan(0);
    foreach ($matches[1] as $lookup) {
        expect($lookup)->toContain("'fs_path'");
        expect($lookup)->toContain("'mount_path'");
        expect($lookup)->toContain("'resource_id'");
        expect($lookup)->toContain("'resource_type'");
    }
});

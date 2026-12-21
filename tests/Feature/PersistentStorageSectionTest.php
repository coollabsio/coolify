<?php

use App\Actions\ResourceStorage\FileStorageMount;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Inertia\Testing\AssertableInertia;

/*
 * The Svelte persistent storage section (Sections\PersistentStorageSection): existing Docker volumes, the save of
 * changed volume rows, the PR suffix saved on its own, and the protection of file mounts that changed somewhere else
 * or are no longer in the Docker Compose file.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['constants.ssh.mux_enabled' => false]);
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user, ['role' => 'owner']);

    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $privateKey->id]);
    $destination = StandaloneDocker::factory()->create(['server_id' => $server->id, 'network' => 'storage-section-test']);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    $this->parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid, 'application_uuid' => $this->application->uuid];
    $this->url = fn (string $name): string => route("project.application.persistent-storage.{$name}", $this->parameters);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function storageSectionVolume(Application $application, string $name, string $mountPath, array $attributes = []): LocalPersistentVolume
{
    return LocalPersistentVolume::create([
        'name' => $name,
        'mount_path' => $mountPath,
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
        ...$attributes,
    ]);
}

it('lists the Docker volumes of the server without Coolify volumes and mounted volumes', function () {
    storageSectionVolume($this->application, 'already-mounted', '/mounted');
    Process::fake(['*' => Process::result(output: "zeta-volume\ncoolify-db\nalready-mounted\nalpha-volume\n")]);

    $this->postJson(($this->url)('existing-volumes'), ['target' => 'self'])
        ->assertOk()
        ->assertJsonPath('volumes', ['alpha-volume', 'zeta-volume']);
});

it('mounts an existing Docker volume under its own name', function () {
    Process::fake(['*' => Process::result(output: "shared-database-data\n")]);

    $this->postJson(($this->url)('add-volume'), [
        'target' => 'self',
        'existing_volume' => 'shared-database-data',
        'name' => '',
        'mount_path' => '/var/lib/data',
    ])->assertOk()->assertJsonPath('tab', 'volumes');

    $volume = $this->application->persistentStorages()->sole();
    expect($volume->name)->toBe('shared-database-data')
        ->and($volume->is_external)->toBeTrue()
        ->and($volume->mount_path)->toBe('/var/lib/data');
});

it('refuses an existing volume that the server does not have', function () {
    Process::fake(['*' => Process::result(output: "other-volume\n")]);

    $this->postJson(($this->url)('add-volume'), [
        'target' => 'self',
        'existing_volume' => 'missing-volume',
        'mount_path' => '/var/lib/data',
    ])->assertOk()->assertJsonPath('toasts.0.description', 'The selected volume is not available on this server.');

    expect($this->application->persistentStorages()->count())->toBe(0);
});

it('saves every changed volume row and stops at a rename until it is confirmed', function () {
    $first = storageSectionVolume($this->application, $this->application->uuid.'-data', '/data');
    $second = storageSectionVolume($this->application, $this->application->uuid.'-cache', '/cache');
    $forms = [
        ['id' => $first->id, 'name' => $first->name, 'mountPath' => '/new-data', 'isPreviewSuffixEnabled' => true],
        ['id' => $second->id, 'name' => $this->application->uuid.'-renamed', 'mountPath' => '/cache', 'isPreviewSuffixEnabled' => true],
    ];

    $this->postJson(($this->url)('volume-update'), ['target' => 'self', 'forms' => $forms])
        ->assertOk()
        ->assertJsonPath('pendingRename', ['storageId' => $second->id, 'from' => $second->name, 'to' => $this->application->uuid.'-renamed']);

    expect($first->fresh()->mount_path)->toBe('/new-data')
        ->and($second->fresh()->name)->toBe($this->application->uuid.'-cache');

    $this->postJson(($this->url)('volume-update'), [
        'target' => 'self',
        'forms' => [$forms[1]],
        'confirmedRename' => ['storageId' => $second->id, 'from' => $second->name, 'to' => $this->application->uuid.'-renamed'],
    ])->assertOk()->assertJsonPath('toasts.0.description', 'Storage updated successfully');

    expect($second->fresh()->name)->toBe($this->application->uuid.'-renamed');
});

it('never renames an existing Docker volume', function () {
    $volume = storageSectionVolume($this->application, 'shared-database-data', '/data', ['is_external' => true]);

    $this->postJson(($this->url)('volume-update'), ['target' => 'self', 'forms' => [
        ['id' => $volume->id, 'name' => 'something-else', 'mountPath' => '/other', 'isPreviewSuffixEnabled' => false],
    ]])->assertOk()->assertJsonMissingPath('pendingRename');

    expect($volume->fresh()->name)->toBe('shared-database-data')
        ->and($volume->fresh()->mount_path)->toBe('/other');
});

it('saves the PR suffix of a volume on its own', function () {
    $volume = storageSectionVolume($this->application, $this->application->uuid.'-data', '/data', ['is_preview_suffix_enabled' => true]);

    $this->postJson(($this->url)('volume-preview-suffix'), ['target' => 'self', 'id' => $volume->id, 'isPreviewSuffixEnabled' => false])
        ->assertOk();

    expect($volume->fresh()->is_preview_suffix_enabled)->toBeFalse()
        ->and($volume->fresh()->mount_path)->toBe('/data');
});

it('does not save a file mount that changed somewhere else after the page loaded it', function () {
    Process::fake();
    $file = LocalFileVolume::create([
        'fs_path' => '/data/app/app.conf',
        'mount_path' => '/etc/app.conf',
        'content' => 'loaded',
        'is_directory' => false,
        'resource_id' => $this->application->id,
        'resource_type' => $this->application->getMorphClass(),
    ]);
    $loadedVersion = FileStorageMount::savedVersion($file);
    $file->forceFill(['content' => 'changed through the API'])->saveQuietly();

    $this->postJson(($this->url)('file-settings'), [
        'target' => 'self', 'id' => $file->id, 'loadedVersion' => $loadedVersion,
        'content' => 'mine', 'isBasedOnGit' => false, 'isPreviewSuffixEnabled' => true,
    ])->assertOk()->assertJsonPath('toasts.0.description', FileStorageMount::CHANGED_ELSEWHERE_MESSAGE);
    expect($file->fresh()->content)->toBe('changed through the API');

    $this->postJson(($this->url)('file-settings'), [
        'target' => 'self', 'id' => $file->id, 'loadedVersion' => FileStorageMount::savedVersion($file->fresh()),
        'content' => 'mine', 'isBasedOnGit' => false, 'isPreviewSuffixEnabled' => true,
    ])->assertOk()->assertJsonPath('toasts.0.type', 'success');
    expect($file->fresh()->content)->toBe('mine');
});

it('flags a file mount that is no longer in the Docker Compose file and refuses edits of it', function () {
    Process::fake();
    $file = LocalFileVolume::create([
        'fs_path' => '/data/app/old.conf',
        'mount_path' => '/etc/old.conf',
        'content' => 'old',
        'is_directory' => false,
        'resource_id' => $this->application->id,
        'resource_type' => $this->application->getMorphClass(),
    ]);
    $file->forceFill(['compose_status' => LocalFileVolume::COMPOSE_STATUS_DETACHED])->saveQuietly();

    $this->get(route('project.application.persistent-storage', $this->parameters))->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.blocks.0.files.0.isDetachedFromCompose', true)
            ->where('sectionProps.blocks.0.files.0.isReadOnly', true)
            ->where('sectionProps.blocks.0.files.0.deletionCheckboxes', [])
            ->where('sectionProps.blocks.0.files.0.deletionActions', ['Only the mount configuration will be removed. The file at '.$file->fs_path.' is not deleted on the server.']));

    $this->postJson(($this->url)('file-save'), [
        'target' => 'self', 'id' => $file->id, 'loadedVersion' => FileStorageMount::savedVersion($file),
        'content' => 'new', 'isBasedOnGit' => false, 'isPreviewSuffixEnabled' => true,
    ])->assertOk()->assertJsonPath('toasts.0.description', FileStorageMount::DETACHED_EDIT_MESSAGE);

    expect($file->fresh()->content)->toBe('old');
});

it('checks container usage for a stale volume only when the removal warning is requested', function () {
    $this->application->forceFill([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  app:\n    image: nginx\n",
    ])->saveQuietly();
    $volume = storageSectionVolume($this->application, 'old-data', '/data');
    Process::fake(['*' => Process::result(output: "web old-data,cache\nworker old-data-backup\n")]);

    $this->get(route('project.application.persistent-storage', $this->parameters))->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.blocks.0.volumes.rows.0.canDeleteStale', true)
            ->where('sectionProps.blocks.0.volumes.rows.0.usedByContainers', []));
    Process::assertNothingRan();

    $this->postJson(($this->url)('volume-usage'), ['target' => 'self'])
        ->assertOk()->assertJsonPath("usage.{$volume->id}", ['web']);
});

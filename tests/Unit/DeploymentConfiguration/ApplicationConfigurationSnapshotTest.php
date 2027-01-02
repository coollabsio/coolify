<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\Team;
use App\Services\DeploymentConfiguration\ConfigurationDiffer;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Arr;
use Illuminate\Support\Str;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

function snapshotTestApplication(array $attributes = []): Application
{
    $team = Team::factory()->create();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    return Application::factory()->create(array_merge([
        'environment_id' => $environment->id,
        'status' => 'running:healthy',
        'fqdn' => 'https://example.com',
        'build_command' => 'npm run build',
        'start_command' => 'npm run start',
    ], $attributes));
}

function markSnapshotTestApplicationDeployed(Application $application): ApplicationDeploymentQueue
{
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => (string) $application->id,
        'deployment_uuid' => (string) Str::uuid(),
        'status' => 'finished',
        'commit' => 'HEAD',
    ]);

    $application->markDeploymentConfigurationApplied($deployment);

    return $deployment->refresh();
}

it('does not report preview deployment toggles as pending production configuration changes', function () {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $application->settings->update(['is_preview_deployments_enabled' => true]);

    expect($application->refresh()->pendingDeploymentConfigurationDiff()->isChanged())->toBeFalse();
});

it('detects build-impacting changes', function () {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $application->update(['build_command' => 'pnpm build']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->isChanged())->toBeTrue()
        ->and($diff->requiresBuild())->toBeTrue()
        ->and(collect($diff->changes())->pluck('label'))->toContain('Build command');
});

it('detects redeploy-only domain changes', function () {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $domains = 'https://new.example.com,https://another.example.com';
    $application->update(['fqdn' => $domains]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'Domains');

    expect($diff->isChanged())->toBeTrue()
        ->and($diff->requiresBuild())->toBeFalse()
        ->and($change)->not->toBeNull()
        ->and($change['expandable'])->toBeTrue()
        ->and($change['new_full_value'])->toBe($domains);
});

it('detects added storage mounts as redeploy-only changes', function (string $type) {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    if ($type === 'volume') {
        LocalPersistentVolume::create([
            'name' => $application->uuid.'-data',
            'mount_path' => '/app/data',
            'resource_id' => $application->id,
            'resource_type' => $application->getMorphClass(),
        ]);
    } else {
        LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate([
            'uuid' => (string) Str::uuid(),
            'fs_path' => application_configuration_dir().'/'.$application->uuid.'/data',
            'mount_path' => '/app/data',
            'is_directory' => $type === 'directory',
            'resource_id' => $application->id,
            'resource_type' => $application->getMorphClass(),
        ]));
    }

    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->isChanged())->toBeTrue()
        ->and($diff->requiresBuild())->toBeFalse()
        ->and(collect($diff->changes())->pluck('section'))->toContain('storage');
})->with(['volume', 'directory', 'file']);

it('detects Docker image reference changes as redeploy-only changes', function (string $field, string $label, string $newValue) {
    $application = snapshotTestApplication([
        'build_pack' => 'dockerimage',
        'docker_registry_image_name' => 'ghcr.io/coollabsio/shoutrrr',
        'docker_registry_image_tag' => '1.3.0-rc.4',
    ]);
    markSnapshotTestApplicationDeployed($application);

    $application->update([$field => $newValue]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', $label);

    expect($diff->isChanged())->toBeTrue()
        ->and($diff->requiresBuild())->toBeFalse()
        ->and($change)->not->toBeNull()
        ->and($change['old_display_value'])->not->toBe($change['new_display_value'])
        ->and($change['new_display_value'])->toBe($newValue);
})->with([
    'image name' => ['docker_registry_image_name', 'Docker image', 'ghcr.io/coollabsio/coolify'],
    'image tag' => ['docker_registry_image_tag', 'Docker image tag or hash', '1.3.0-rc.5'],
]);

it('detects deployment hook changes as redeploy-only changes', function (string $field, string $label, string $newValue) {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $application->update([$field => $newValue]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->requiresBuild())->toBeFalse()
        ->and(collect($diff->changes())->pluck('label'))->toContain($label);
})->with([
    'pre-deployment command' => ['pre_deployment_command', 'Pre-deployment command', 'php artisan migrate --force'],
    'pre-deployment container' => ['pre_deployment_command_container', 'Pre-deployment command container', 'web'],
    'post-deployment command' => ['post_deployment_command', 'Post-deployment command', 'php artisan cache:clear'],
    'post-deployment container' => ['post_deployment_command_container', 'Post-deployment command container', 'worker'],
]);

it('detects HTTP basic auth hash setting changes as redeploy-only changes', function (string $field, string $label, string|int $newValue) {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $application->update([$field => $newValue]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->requiresBuild())->toBeFalse()
        ->and(collect($diff->changes())->pluck('label'))->toContain($label);
})->with([
    'hash algorithm' => ['http_basic_auth_hash_algorithm', 'HTTP basic auth hash algorithm', 'argon2id'],
    'bcrypt cost factor' => ['http_basic_auth_bcrypt_cost', 'HTTP basic auth bcrypt cost factor', 4],
    'Argon2id memory' => ['http_basic_auth_argon2id_memory_cost', 'HTTP basic auth Argon2id memory (KiB)', 8192],
    'Argon2id iterations' => ['http_basic_auth_argon2id_time_cost', 'HTTP basic auth Argon2id iterations', 2],
]);

it('detects source integration changes as build changes', function (string $field, string $label, mixed $newValue) {
    $application = snapshotTestApplication([
        'source_id' => 1,
        'source_type' => 'App\\Models\\GithubApp',
    ]);
    markSnapshotTestApplicationDeployed($application);

    $application->forceFill([$field => $newValue])->save();
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->requiresBuild())->toBeTrue()
        ->and(collect($diff->changes())->pluck('label'))->toContain($label);
})->with([
    'source ID' => ['source_id', 'Source ID', 2],
    'source type' => ['source_type', 'Source type', 'App\\Models\\GitlabApp'],
]);

it('detects build-affecting application settings', function (string $field, string $label) {
    $application = snapshotTestApplication();
    $application->settings->update([$field => false]);
    markSnapshotTestApplicationDeployed($application);

    $application->settings->update([$field => true]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->requiresBuild())->toBeTrue()
        ->and(collect($diff->changes())->pluck('label'))->toContain($label);
})->with([
    'static site' => ['is_static', 'Static site'],
    'single-page application' => ['is_spa', 'Single-page application'],
    'Git submodules' => ['is_git_submodules_enabled', 'Git submodules'],
    'Git LFS' => ['is_git_lfs_enabled', 'Git LFS'],
    'shallow clone' => ['is_git_shallow_clone_enabled', 'Shallow clone'],
    'environment variable sorting' => ['is_env_sorting_enabled', 'Sort environment variables'],
]);

it('detects runtime-affecting application settings as redeploy-only changes', function (string $field, string $label, mixed $newValue) {
    $application = snapshotTestApplication();
    $application->settings->update([$field => is_bool($newValue) ? ! $newValue : null]);
    markSnapshotTestApplicationDeployed($application);

    $application->settings->update([$field => $newValue]);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect($diff->requiresBuild())->toBeFalse()
        ->and(collect($diff->changes())->pluck('label'))->toContain($label);
})->with([
    'consistent container name' => ['is_consistent_container_name_enabled', 'Consistent container name', true],
    'container label escaping' => ['is_container_label_escape_enabled', 'Escape container labels', false],
    'container labels read-only' => ['is_container_label_readonly_enabled', 'Read-only container labels', false],
    'log drain' => ['is_log_drain_enabled', 'Log drain', true],
    'Swarm worker nodes' => ['is_swarm_only_worker_nodes', 'Swarm worker nodes only', true],
    'stop grace period' => ['stop_grace_period', 'Stop grace period', 45],
    'preserve repository' => ['is_preserve_repository_enabled', 'Preserve repository', true],
]);

it('classifies runtime options as redeploy-only and custom nginx configuration as build-affecting', function () {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    $application->update(['custom_docker_run_options' => '--init']);

    expect($application->refresh()->pendingDeploymentConfigurationDiff()->requiresBuild())->toBeFalse();

    markSnapshotTestApplicationDeployed($application->refresh());
    $application->update(['custom_nginx_configuration' => 'server { listen 80; }']);

    expect($application->refresh()->pendingDeploymentConfigurationDiff()->requiresBuild())->toBeTrue();
});

it('needs a build for a changed start command only when the build pack writes it into the image', function (string $buildPack, bool $requiresBuild) {
    $application = snapshotTestApplication(['build_pack' => $buildPack]);
    markSnapshotTestApplicationDeployed($application);

    $application->update(['start_command' => 'npm run start:prod']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect(collect($diff->changes())->pluck('label')->all())->toBe(['Start command'])
        ->and($diff->requiresBuild())->toBe($requiresBuild);
})->with([
    'nixpacks' => ['nixpacks', true],
    'railpack' => ['railpack', true],
    'dockerfile' => ['dockerfile', false],
]);

it('needs a build for a changed runtime-only variable only when the build pack reads it', function (string $buildPack, string $key, bool $requiresBuild) {
    $application = snapshotTestApplication(['build_pack' => $buildPack]);
    $variable = EnvironmentVariable::create([
        'key' => $key,
        'value' => 'ffmpeg',
        'is_buildtime' => false,
        'is_runtime' => true,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    markSnapshotTestApplicationDeployed($application->refresh());

    $variable->update(['value' => 'chromium']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();

    expect(collect($diff->changes())->pluck('label')->all())->toBe([$key])
        ->and($diff->requiresBuild())->toBe($requiresBuild);
})->with([
    'Railpack variable with Railpack' => ['railpack', 'RAILPACK_DEPLOY_APT_PACKAGES', true],
    'Nixpacks variable with Nixpacks' => ['nixpacks', 'NIXPACKS_APT_PKGS', true],
    'other variable with Railpack' => ['railpack', 'APT_PACKAGES', false],
    'Railpack variable with a Dockerfile' => ['dockerfile', 'RAILPACK_DEPLOY_APT_PACKAGES', false],
]);

it('does not report an unchanged start command against a snapshot from before it needed a build', function () {
    $application = snapshotTestApplication(['build_pack' => 'railpack'])->refresh();
    $previousSnapshot = $application->deploymentConfigurationSnapshot();
    data_set(
        $previousSnapshot,
        'sections.runtime.items',
        collect(data_get($previousSnapshot, 'sections.runtime.items'))
            ->map(fn (array $item): array => $item['key'] === 'start_command' ? [...$item, 'impact' => 'redeploy'] : $item)
            ->all(),
    );

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $application->deploymentConfigurationSnapshot())->isChanged())->toBeFalse();
});

it('keeps Docker run options compatible with older build-section snapshots', function () {
    $application = snapshotTestApplication(['custom_docker_run_options' => '--init'])->refresh();
    $previousSnapshot = $application->deploymentConfigurationSnapshot();
    $buildItems = collect(data_get($previousSnapshot, 'sections.build.items'));

    expect($buildItems->pluck('key'))->toContain('custom_docker_run_options');

    data_set(
        $previousSnapshot,
        'sections.build.items',
        $buildItems->map(function (array $item): array {
            if ($item['key'] === 'custom_docker_run_options') {
                $item['impact'] = 'build';
            }

            return $item;
        })->all(),
    );

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $application->deploymentConfigurationSnapshot())->isChanged())->toBeFalse();

    $application->update(['custom_docker_run_options' => '--rm']);

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $application->refresh()->deploymentConfigurationSnapshot())->requiresBuild())->toBeFalse();
});

it('does not report newly tracked settings when an older snapshot omitted their default values', function () {
    $application = snapshotTestApplication();
    $application->settings->update(['stop_grace_period' => DEFAULT_STOP_GRACE_PERIOD_SECONDS]);
    $currentSnapshot = $application->deploymentConfigurationSnapshot();
    $introducedKeys = [
        'is_static',
        'is_spa',
        'is_git_submodules_enabled',
        'is_git_lfs_enabled',
        'is_git_shallow_clone_enabled',
        'is_env_sorting_enabled',
        'is_consistent_container_name_enabled',
        'is_container_label_escape_enabled',
        'is_container_label_readonly_enabled',
        'is_log_drain_enabled',
        'is_swarm_only_worker_nodes',
        'is_preserve_repository_enabled',
        'stop_grace_period',
    ];
    $previousSnapshot = $currentSnapshot;

    foreach (['build', 'runtime'] as $section) {
        data_set(
            $previousSnapshot,
            "sections.{$section}.items",
            collect(data_get($previousSnapshot, "sections.{$section}.items"))
                ->reject(fn (array $item): bool => in_array($item['key'], $introducedKeys, true))
                ->values()
                ->all(),
        );
    }

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $currentSnapshot)->isChanged())->toBeFalse();
});

it('accepts the historical environment sorting default in older snapshots', function () {
    $application = snapshotTestApplication();
    $application->settings->update(['is_env_sorting_enabled' => true]);
    $currentSnapshot = $application->deploymentConfigurationSnapshot();
    $previousSnapshot = $currentSnapshot;
    data_set(
        $previousSnapshot,
        'sections.build.items',
        collect(data_get($previousSnapshot, 'sections.build.items'))
            ->reject(fn (array $item): bool => $item['key'] === 'is_env_sorting_enabled')
            ->values()
            ->all(),
    );

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $currentSnapshot)->isChanged())->toBeFalse();
});

it('does not report newly tracked static configuration as a pending change', function () {
    $application = snapshotTestApplication();
    $currentSnapshot = $application->deploymentConfigurationSnapshot();
    $previousSnapshot = $currentSnapshot;

    data_set($currentSnapshot, 'sections.runtime.items', [
        ...data_get($currentSnapshot, 'sections.runtime.items'),
        [
            'key' => 'newly_tracked_setting',
            'label' => 'Newly tracked setting',
            'impact' => 'redeploy',
            'compare_value' => 'already configured',
            'display_value' => 'already configured',
        ],
    ]);

    expect(app(ConfigurationDiffer::class)->diff($previousSnapshot, $currentSnapshot)->isChanged())->toBeFalse();
});

it('detects environment variable value changes without exposing secret values', function () {
    $application = snapshotTestApplication();
    EnvironmentVariable::create([
        'key' => 'API_TOKEN',
        'value' => 'old-secret',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => true,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    markSnapshotTestApplicationDeployed($application->refresh());

    $application->environment_variables()->where('key', 'API_TOKEN')->first()->update(['value' => 'new-secret']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    // Locked (is_shown_once) variables are always redacted in the diff
    expect($change)->not->toBeNull()
        ->and($change['display_summary'])->toBe('Changed')
        ->and($change['old_display_value'])->toBe('••••••••')
        ->and($change['new_display_value'])->toBe('••••••••')
        ->and(json_encode($diff->toArray()))->not->toContain('old-secret')->not->toContain('new-secret');
});

it('detects environment variable value changes for unlocked variables', function () {
    $application = snapshotTestApplication();
    EnvironmentVariable::create([
        'key' => 'API_TOKEN',
        'value' => 'old-secret',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    markSnapshotTestApplicationDeployed($application->refresh());

    $application->environment_variables()->where('key', 'API_TOKEN')->first()->update(['value' => 'new-secret']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    expect($change)->not->toBeNull()
        ->and($change['display_summary'])->toBeNull()
        ->and($change['old_display_value'])->toBe('old-secret')
        ->and($change['new_display_value'])->toBe('new-secret')
        ->and(json_encode($diff->toArray()))->toContain('old-secret')->toContain('new-secret');
});

it('describes added unlocked environment variables with their value', function () {
    $application = snapshotTestApplication();
    markSnapshotTestApplicationDeployed($application);

    EnvironmentVariable::create([
        'key' => 'API_TOKEN',
        'value' => 'new-secret',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);

    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    expect($change)->not->toBeNull()
        ->and($change['display_summary'])->toBeNull()
        ->and($change['old_display_value'])->toBe('-')
        ->and($change['new_display_value'])->toBe('new-secret')
        ->and(json_encode($diff->toArray()))->toContain('new-secret');
});

it('hides the old value of an environment variable that was locked after the deployment and then deleted', function () {
    $application = snapshotTestApplication();
    $variable = EnvironmentVariable::create([
        'key' => 'API_TOKEN',
        'value' => 'deployed-secret',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    markSnapshotTestApplicationDeployed($application->refresh());

    $variable->update(['is_shown_once' => true]);
    $variable->delete();
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    expect($change)->not->toBeNull()
        ->and($change['type'])->toBe('removed')
        ->and($change['sensitive'])->toBeTrue()
        ->and($change['old_display_value'])->toBe('••••••••')
        ->and($change['new_display_value'])->toBe('-')
        ->and(json_encode($diff->toArray()))->not->toContain('deployed-secret');
});

it('hides the old value of an environment variable that was locked after the deployment and then replaced by a new variable with the same key', function () {
    $application = snapshotTestApplication();
    $attributes = [
        'key' => 'API_TOKEN',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ];
    $variable = EnvironmentVariable::create([...$attributes, 'value' => 'deployed-secret']);
    markSnapshotTestApplicationDeployed($application->refresh());
    $deployedHash = $application->deploymentConfigurationHash();

    $variable->update(['is_shown_once' => true]);
    $variable->delete();
    EnvironmentVariable::create([...$attributes, 'value' => 'placeholder']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    expect($change)->not->toBeNull()
        ->and($change['type'])->toBe('changed')
        ->and($change['sensitive'])->toBeTrue()
        ->and($change['old_display_value'])->toBe('••••••••')
        ->and($change['old_full_value'])->toBeNull()
        ->and(json_encode($diff->toArray()))->not->toContain('deployed-secret');

    // The variable uuid only identifies the variable: the same value in a new row is not a configuration change.
    EnvironmentVariable::where('resourceable_id', $application->id)->where('key', 'API_TOKEN')->delete();
    EnvironmentVariable::create([...$attributes, 'value' => 'deployed-secret']);

    expect($application->refresh()->deploymentConfigurationHash())->toBe($deployedHash)
        ->and($application->pendingDeploymentConfigurationDiff()->isChanged())->toBeFalse();
});

it('hides the old value of an environment variable that was locked after the deployment and then renamed to free its key', function () {
    $application = snapshotTestApplication();
    $attributes = [
        'key' => 'API_TOKEN',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ];
    $variable = EnvironmentVariable::create([...$attributes, 'value' => 'deployed-secret']);
    markSnapshotTestApplicationDeployed($application->refresh());

    $variable->update(['is_shown_once' => true]);
    $variable->update(['key' => 'API_TOKEN_RENAMED']);
    EnvironmentVariable::create([...$attributes, 'value' => 'placeholder']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $changes = collect($diff->changes())->keyBy('label');

    expect($changes->get('API_TOKEN')['type'])->toBe('changed')
        ->and($changes->get('API_TOKEN')['sensitive'])->toBeTrue()
        ->and($changes->get('API_TOKEN_RENAMED')['type'])->toBe('added')
        ->and($changes->get('API_TOKEN_RENAMED')['sensitive'])->toBeTrue()
        ->and(json_encode($diff->toArray()))->not->toContain('deployed-secret');
});

it('hides a changed environment variable value when the deployed snapshot does not record which variable had the key', function () {
    $application = snapshotTestApplication();
    $variable = EnvironmentVariable::create([
        'key' => 'API_TOKEN',
        'value' => 'deployed-secret',
        'is_buildtime' => false,
        'is_runtime' => true,
        'is_preview' => false,
        'is_shown_once' => false,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    $deployment = markSnapshotTestApplicationDeployed($application->refresh());
    $snapshot = $deployment->configuration_snapshot;
    $snapshot['sections']['environment']['items'] = collect($snapshot['sections']['environment']['items'])
        ->map(fn (array $item): array => Arr::except($item, 'variable_uuid'))
        ->all();
    $deployment->update(['configuration_snapshot' => $snapshot]);

    $variable->update(['value' => 'placeholder']);
    $diff = $application->refresh()->pendingDeploymentConfigurationDiff();
    $change = collect($diff->changes())->firstWhere('label', 'API_TOKEN');

    expect($change)->not->toBeNull()
        ->and($change['type'])->toBe('changed')
        ->and($change['sensitive'])->toBeTrue()
        ->and(json_encode($diff->toArray()))->not->toContain('deployed-secret');
});

it('does not report Docker Compose preview volumes as pending production changes', function () {
    $application = snapshotTestApplication(['build_pack' => 'dockercompose']);
    $previewVolume = fn (): LocalPersistentVolume => LocalPersistentVolume::create([
        'name' => $application->uuid.'_data-pr-42',
        'mount_path' => '/app/data',
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
    ]);

    // A preview deployment adds its volume after the production deployment.
    markSnapshotTestApplicationDeployed($application);
    $volume = $previewVolume();
    expect($application->refresh()->pendingDeploymentConfigurationDiff()->isChanged())->toBeFalse();

    // An older production snapshot contains the volume, and the preview cleanup removes it.
    $volume->delete();
    $previewVolume();
    markSnapshotTestApplicationDeployed($application);
    LocalPersistentVolume::query()->where('name', $application->uuid.'_data-pr-42')->delete();
    expect($application->refresh()->pendingDeploymentConfigurationDiff()->isChanged())->toBeFalse();
});

it('does not store the HTTP basic auth password in the snapshot', function () {
    $application = snapshotTestApplication([
        'is_http_basic_auth_enabled' => true,
        'http_basic_auth_username' => 'admin',
        'http_basic_auth_password' => 'basic-auth-secret',
    ]);
    $deployment = markSnapshotTestApplicationDeployed($application);

    expect(json_encode($deployment->configuration_snapshot))->toContain('http_basic_auth_password')
        ->not->toContain('basic-auth-secret');
});

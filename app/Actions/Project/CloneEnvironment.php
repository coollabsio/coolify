<?php

namespace App\Actions\Project;

use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Enums\AccessLevel;
use App\Jobs\VolumeCloneJob;
use App\Models\Environment;
use App\Models\Project;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Support\ValidationPatterns;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Clones every resource of an environment into a new environment of the same project or into a new project (the clone
 * page). Livewire\Project\CloneMe and its Svelte version (Web\Project\EnvironmentCloneController) use this action.
 * The caller authorizes `update` on the project and validates the destination and the new name first.
 */
class CloneEnvironment
{
    use AsAction;

    /**
     * The rules of the clone form (Livewire CloneMe::clone()).
     *
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'selectedDestination' => 'required',
            'newName' => ValidationPatterns::nameRules(),
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge([
            'selectedServer' => 'Please select a server.',
            'selectedDestination' => 'Please select a server & destination.',
            'newName.required' => 'Please enter a name for the new project or environment.',
        ], ValidationPatterns::nameMessages());
    }

    /**
     * @param  'environment'|'project'|string  $type
     * @return array{0: Project, 1: Environment} the project and the environment of the clones
     *
     * @throws AuthorizationException
     * @throws \Exception with the message for the error toast
     */
    public function handle(User $user, Project $project, ?Environment $environment, string $type, string $newName, ?string $destinationUuid, bool $cloneVolumeData): array
    {
        $gate = Gate::forUser($user);
        $teamId = $project->team_id;
        if ($type === 'project' && ! app(AccessResolver::class)->allowsTeamWide($user, AccessLevel::Write, $teamId)) {
            throw new AuthorizationException('You are not allowed to create projects in this team.');
        }
        if (! $environment || (int) $environment->project_id !== (int) $project->id) {
            throw new \Exception('Environment not found.');
        }
        if ($cloneVolumeData) {
            foreach ([...$environment->applications, ...$environment->databases(), ...$environment->services] as $source) {
                $gate->authorize(CloneVolumeDataWithSourceStopped::sourceAbility($source), $source);
            }
        }
        $selectedDestination = $this->findProjectTeamDestination($project, $destinationUuid);
        if (! $selectedDestination) {
            throw new \Exception('Destination not found.');
        }
        $gate->authorize('placeResource', $selectedDestination->server);
        auditLog('ui.project.clone_started', [
            'team_id' => $project->team_id,
            'project_uuid' => $project->uuid,
            'project_name' => $project->name,
            'clone_type' => $type,
            'new_name' => $newName,
            'destination_uuid' => $selectedDestination->uuid,
        ]);

        return DB::transaction(fn () => $this->cloneInto($project, $environment, $type, $newName, $cloneVolumeData, $teamId, $selectedDestination));
    }

    /**
     * @return array{0: Project, 1: Environment}
     */
    private function cloneInto(Project $sourceProject, Environment $sourceEnvironment, string $type, string $newName, bool $cloneVolumeData, int $teamId, StandaloneDocker|SwarmDocker $selectedDestination): array
    {
        if ($type === 'project') {
            $foundProject = Project::query()->where('team_id', $teamId)->where('name', $newName)->first();
            if ($foundProject) {
                throw new \Exception('Project with the same name already exists.');
            }
            $project = Project::create([
                'name' => $newName,
                'team_id' => $teamId,
                'description' => $sourceProject->description.' (clone)',
            ]);
            if ($sourceEnvironment->name !== 'production') {
                $project->environments()->create([
                    'name' => $sourceEnvironment->name,
                    'uuid' => new_public_id(),
                ]);
            }
            $environment = $project->environments->where('name', $sourceEnvironment->name)->first();
        } else {
            $foundEnv = $sourceProject->environments()->where('name', $newName)->first();
            if ($foundEnv) {
                throw new \Exception('Environment with the same name already exists.');
            }
            $project = $sourceProject;
            $environment = $sourceProject->environments()->create([
                'name' => $newName,
                'uuid' => new_public_id(),
            ]);
        }
        $applications = $sourceEnvironment->applications;
        $databases = $sourceEnvironment->databases();
        $services = $sourceEnvironment->services;
        foreach ($applications as $application) {
            clone_application($application, $selectedDestination, [
                'environment_id' => $environment->id,
            ], $cloneVolumeData);
        }

        foreach ($databases as $database) {
            foreach ($database->persistentStorages()->get() as $volume) {
                $volume->ensureCloneTargetIsAvailable($database->destination->server, $selectedDestination->server);
            }
            $uuid = new_public_id();
            // A clone is not managed by coolify.json.
            $newDatabase = $database->replicate([
                'id',
                'created_at',
                'updated_at',
                'config_key',
            ])->fill([
                'uuid' => $uuid,
                'status' => 'exited',
                'started_at' => null,
                'environment_id' => $environment->id,
                'destination_id' => $selectedDestination->id,
                'destination_type' => $selectedDestination->getMorphClass(),
            ]);
            $newDatabase->save();

            $tags = $database->tags;
            foreach ($tags as $tag) {
                $newDatabase->tags()->attach($tag->id);
            }

            $newDatabase->persistentStorages()->delete();
            $pendingVolumeClones = [];
            $persistentVolumes = $database->persistentStorages()->get();
            foreach ($persistentVolumes as $volume) {
                $originalName = $volume->name;
                $newName = '';

                if ($volume->is_external) {
                    $newName = $originalName;
                } elseif (str_starts_with($originalName, 'postgres-data-')) {
                    $newName = 'postgres-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'mysql-data-')) {
                    $newName = 'mysql-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'redis-data-')) {
                    $newName = 'redis-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'clickhouse-data-')) {
                    $newName = 'clickhouse-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'influxdb-data-')) {
                    $newName = 'influxdb-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'influxdb-config-')) {
                    $newName = 'influxdb-config-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'mariadb-data-')) {
                    $newName = 'mariadb-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'mongodb-data-')) {
                    $newName = 'mongodb-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'keydb-data-')) {
                    $newName = 'keydb-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'dragonfly-data-')) {
                    $newName = 'dragonfly-data-'.$newDatabase->uuid;
                } elseif (str_starts_with($originalName, 'sqlite-data-')) {
                    $newName = 'sqlite-data-'.$newDatabase->uuid;
                } else {
                    if (str_starts_with($volume->name, $database->uuid)) {
                        $newName = str($volume->name)->replace($database->uuid, $newDatabase->uuid);
                    } else {
                        $newName = $newDatabase->uuid.'-'.$volume->name;
                    }
                }

                $newPersistentVolume = $volume->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                    'uuid',
                ])->fill([
                    'name' => $newName,
                    'resource_id' => $newDatabase->id,
                ]);
                $newPersistentVolume->save();

                if ($volume->shouldCopyDataWhenCloning($cloneVolumeData)) {
                    $pendingVolumeClones[] = new VolumeCloneJob(
                        $volume->name,
                        $newPersistentVolume->name,
                        $database->destination->server,
                        $newDatabase->destination->server,
                        $newPersistentVolume,
                    );
                }
            }

            CloneVolumeDataWithSourceStopped::run($database, $pendingVolumeClones);

            $fileStorages = $database->fileStorages()->get();
            foreach ($fileStorages as $storage) {
                $newStorage = $storage->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                ])->fill([
                    'resource_id' => $newDatabase->id,
                ]);
                $newStorage->save();
            }

            $scheduledBackups = $database->scheduledBackups()->get();
            foreach ($scheduledBackups as $backup) {
                $uuid = new_public_id();
                $newBackup = $backup->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                ])->fill([
                    'uuid' => $uuid,
                    'database_id' => $newDatabase->id,
                    'database_type' => $newDatabase->getMorphClass(),
                    'team_id' => $teamId,
                ]);
                $newBackup->save();
                $backup->copyS3StoragesTo($newBackup);
            }

            $environmentVaribles = $database->environment_variables()->get();
            foreach ($environmentVaribles as $environmentVarible) {
                $payload = [];
                $payload['resourceable_id'] = $newDatabase->id;
                $payload['resourceable_type'] = $newDatabase->getMorphClass();
                $newEnvironmentVariable = $environmentVarible->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                    'config_meta',
                ])->fill($payload);
                $newEnvironmentVariable->save();
            }

            $database->cloneSecretManagerLinkTo($newDatabase);
        }

        foreach ($services as $service) {
            clone_service($service, $selectedDestination, [
                'name' => $service->name,
                'environment_id' => $environment->id,
            ], $cloneVolumeData);
        }

        return [$project, $environment];
    }

    private function findProjectTeamDestination(Project $project, ?string $uuid): StandaloneDocker|SwarmDocker|null
    {
        if (blank($uuid)) {
            return null;
        }

        $teamId = $project->team_id;
        $destination = StandaloneDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first()
            ?? SwarmDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first();

        return $destination?->server?->canHostResources() ? $destination : null;
    }
}

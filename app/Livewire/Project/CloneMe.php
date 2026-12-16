<?php

namespace App\Livewire\Project;

use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Enums\AccessLevel;
use App\Jobs\VolumeCloneJob;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\Access\AccessResolver;
use App\Support\ValidationPatterns;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

class CloneMe extends Component
{
    use AuthorizesRequests;

    public string $project_uuid;

    public string $environment_uuid;

    public int $project_id;

    public Project $project;

    public $environments;

    public $servers;

    public ?Environment $environment = null;

    public ?int $selectedServer = null;

    public ?string $selectedDestination = null;

    public ?Server $server = null;

    public $resources = [];

    public string $newName = '';

    public bool $cloneVolumeData = false;

    protected function messages(): array
    {
        return array_merge([
            'selectedServer' => 'Please select a server.',
            'selectedDestination' => 'Please select a server & destination.',
            'newName.required' => 'Please enter a name for the new project or environment.',
        ], ValidationPatterns::nameMessages());
    }

    public function mount($project_uuid)
    {
        $this->project_uuid = $project_uuid;
        $this->project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $this->environment = $this->project->environments->where('uuid', $this->environment_uuid)->first();
        $this->project_id = $this->project->id;
        $this->servers = Server::query()
            ->where('team_id', $this->project->team_id)
            ->get()
            ->reject(fn ($server) => $server->isBuildServer())
            ->filter(fn ($server) => Gate::allows('placeResource', $server))
            ->values();
        $this->newName = str(clone_resource_name($this->project->name, new_public_id()))->slug();
    }

    public function toggleVolumeCloning(bool $value)
    {
        $this->cloneVolumeData = $value;
    }

    public function render()
    {
        return view('livewire.project.clone-me');
    }

    public function selectServer($server_id, $destination_uuid)
    {
        if ($server_id == $this->selectedServer && $destination_uuid === $this->selectedDestination) {
            $this->selectedServer = null;
            $this->selectedDestination = null;
            $this->server = null;

            return;
        }
        $this->selectedServer = $server_id;
        $this->selectedDestination = $destination_uuid;
        $this->server = $this->servers->where('id', $server_id)->first();
    }

    public function clone(string $type)
    {
        try {
            $this->authorize('update', $this->project);
            $this->validate([
                'selectedDestination' => 'required',
                'newName' => ValidationPatterns::nameRules(),
            ]);
            $teamId = $this->project->team_id;
            if ($type === 'project' && ! app(AccessResolver::class)->allowsTeamWide(auth()->user(), AccessLevel::Write, $teamId)) {
                throw new AuthorizationException('You are not allowed to create projects in this team.');
            }
            if (! $this->environment || (int) $this->environment->project_id !== (int) $this->project->id) {
                throw new \Exception('Environment not found.');
            }
            if ($this->cloneVolumeData) {
                foreach ([...$this->environment->applications, ...$this->environment->databases(), ...$this->environment->services] as $source) {
                    $this->authorize(CloneVolumeDataWithSourceStopped::sourceAbility($source), $source);
                }
            }
            $selectedDestination = $this->findProjectTeamDestination($this->selectedDestination);
            if (! $selectedDestination) {
                throw new \Exception('Destination not found.');
            }
            $this->authorize('placeResource', $selectedDestination->server);
            auditLog('ui.project.clone_started', [
                'team_id' => $this->project->team_id,
                'project_uuid' => $this->project->uuid,
                'project_name' => $this->project->name,
                'clone_type' => $type,
                'new_name' => $this->newName,
                'destination_uuid' => $selectedDestination->uuid,
            ]);
            [$project, $environment] = DB::transaction(fn () => $this->cloneInto($type, $teamId, $selectedDestination));
        } catch (\Exception $e) {
            handleError($e, $this);

            return;
        }

        return redirect()->route('project.resource.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
        ]);
    }

    /**
     * @return array{0: Project, 1: Environment}
     */
    private function cloneInto(string $type, int $teamId, StandaloneDocker|SwarmDocker $selectedDestination): array
    {
        if ($type === 'project') {
            $foundProject = Project::query()->where('team_id', $teamId)->where('name', $this->newName)->first();
            if ($foundProject) {
                throw new \Exception('Project with the same name already exists.');
            }
            $project = Project::create([
                'name' => $this->newName,
                'team_id' => $teamId,
                'description' => $this->project->description.' (clone)',
            ]);
            if ($this->environment->name !== 'production') {
                $project->environments()->create([
                    'name' => $this->environment->name,
                    'uuid' => new_public_id(),
                ]);
            }
            $environment = $project->environments->where('name', $this->environment->name)->first();
        } else {
            $foundEnv = $this->project->environments()->where('name', $this->newName)->first();
            if ($foundEnv) {
                throw new \Exception('Environment with the same name already exists.');
            }
            $project = $this->project;
            $environment = $this->project->environments()->create([
                'name' => $this->newName,
                'uuid' => new_public_id(),
            ]);
        }
        $applications = $this->environment->applications;
        $databases = $this->environment->databases();
        $services = $this->environment->services;
        foreach ($applications as $application) {
            clone_application($application, $selectedDestination, [
                'environment_id' => $environment->id,
            ], $this->cloneVolumeData);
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
                } elseif (str_starts_with($originalName, 'cassandra-data-')) {
                    $newName = 'cassandra-data-'.$newDatabase->uuid;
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

                if ($volume->shouldCopyDataWhenCloning($this->cloneVolumeData)) {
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
            ], $this->cloneVolumeData);
        }

        return [$project, $environment];
    }

    private function findProjectTeamDestination(?string $uuid): StandaloneDocker|SwarmDocker|null
    {
        if (blank($uuid)) {
            return null;
        }

        $teamId = $this->project->team_id;
        $destination = StandaloneDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first()
            ?? SwarmDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first();

        return $destination?->server?->canHostResources() ? $destination : null;
    }
}

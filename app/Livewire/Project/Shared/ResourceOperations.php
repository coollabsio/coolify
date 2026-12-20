<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\CloneResource;
use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Actions\Shared\MigrateResourceToDestination;
use App\Actions\Shared\MoveResourceToEnvironment;
use App\Actions\Shared\ResourceOperationTargets;
use App\Models\EnvironmentVariable;
use App\Models\Project;
use App\Models\Server;
use App\Services\ProjectConfig\ConfigExporter;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Livewire\Component;
use Symfony\Component\HttpFoundation\StreamedResponse;

class ResourceOperations extends Component
{
    use AuthorizesRequests;

    public $resource;

    public $projectUuid;

    public $environmentUuid;

    public $projects;

    public $servers;

    public $buildServers;

    public bool $cloneVolumeData = false;

    public bool $migrateVolumeData = true;

    public function mount()
    {
        $parameters = get_route_parameters();
        $this->projectUuid = data_get($parameters, 'project_uuid');
        $this->environmentUuid = data_get($parameters, 'environment_uuid');
        $teamId = ResourceOperationTargets::teamId($this->resource);
        $this->projects = Project::query()->where('team_id', $teamId)->orderByRaw('LOWER(name)')->get();
        $servers = Server::query()->where('team_id', $teamId)->get();
        $this->servers = $servers->reject(fn ($server) => $server->isBuildServer())
            ->filter(fn ($server) => Gate::allows('placeResource', $server))
            ->values();
        $this->buildServers = $servers->filter(fn ($server) => $server->isBuildServer());
    }

    public function toggleVolumeCloning(bool $value)
    {
        $this->cloneVolumeData = $value;
    }

    public function toggleVolumeMigration(bool $value): void
    {
        $this->migrateVolumeData = $value;
    }

    public function cloneTo($destination_uuid, $environment_id = null)
    {
        try {
            $this->authorize('update', $this->resource);
            if ($this->cloneVolumeData) {
                $this->authorize(CloneVolumeDataWithSourceStopped::sourceAbility($this->resource), $this->resource);
            }

            $new_environment = $this->resource->environment;
            if ($environment_id !== null) {
                $new_environment = ResourceOperationTargets::environment($this->resource, $environment_id);
                if (! $new_environment) {
                    return $this->addError('environment_id', 'Environment not found.');
                }
            }
            $this->authorize('createAnyResource', [$new_environment]);
            if ((int) $new_environment->id !== (int) $this->resource->environment_id) {
                EnvironmentVariable::authorizeSharedVariableReferencesInEnvironment($this->resource, $new_environment);
            }

            $new_destination = ResourceOperationTargets::destination($this->resource, $destination_uuid);
            if (! $new_destination) {
                return $this->addError('destination_id', 'Destination not found.');
            }
            if (! $new_destination->server->canHostResources()) {
                return $this->addError('destination_id', 'The selected server cannot host resources.');
            }

            $new_resource = CloneResource::run($this->resource, $new_destination, $new_environment, $this->cloneVolumeData);
            $route = $new_resource ? ResourceOperationTargets::configurationUrl($new_resource, $new_environment->project->uuid, $new_environment->uuid) : null;
            if ($route) {
                return redirect()->to($route);
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function moveTo($environment_id)
    {
        try {
            $this->authorize('update', $this->resource);
            $new_environment = ResourceOperationTargets::environment($this->resource, $environment_id);
            if (! $new_environment) {
                return $this->addError('environment_id', 'Environment not found.');
            }
            $this->authorize('createAnyResource', [$new_environment]);
            MoveResourceToEnvironment::run($this->resource, $new_environment);
            $route = ResourceOperationTargets::configurationUrl($this->resource, $new_environment->project->uuid, $new_environment->uuid);
            if ($route) {
                return redirect()->to($route);
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function migrateTo(string $destination_uuid)
    {
        try {
            $this->authorize('update', $this->resource);

            $new_destination = ResourceOperationTargets::destination($this->resource, $destination_uuid);
            if (! $new_destination) {
                return $this->dispatch('error', 'Destination not found.');
            }

            $result = MigrateResourceToDestination::run(
                $this->resource,
                $new_destination,
                $this->migrateVolumeData,
            );

            $this->dispatch('success', $result['message']);

            $this->resource->loadMissing('environment.project');
            $projectUuid = $this->projectUuid ?? $this->resource->environment?->project?->uuid;
            $environmentUuid = $this->environmentUuid ?? $this->resource->environment?->uuid;

            if (! $projectUuid || ! $environmentUuid) {
                return null;
            }

            $route = ResourceOperationTargets::configurationUrl($this->resource, $projectUuid, $environmentUuid);
            if (! $route) {
                return null;
            }

            return redirect()->to($route);
        } catch (ValidationException $e) {
            $message = collect($e->errors())->flatten()->first() ?? $e->getMessage();

            return $this->dispatch('error', $message);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function downloadExport(): ?StreamedResponse
    {
        try {
            $this->authorize('view', $this->resource);
            // Commands and Compose files can hold credentials.
            abort_unless(auth()->user()->isAdminOfTeam(ResourceOperationTargets::teamId($this->resource)), 403, 'Only a team admin can do this.');
            $file = json_encode(app(ConfigExporter::class)->export($this->resource->environment, $this->resource), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";

            return response()->streamDownload(fn () => print ($file), 'coolify.json', ['Content-Type' => 'application/json']);
        } catch (\Throwable $e) {
            handleError($e, $this);

            return null;
        }
    }

    public function render()
    {
        return view('livewire.project.shared.resource-operations', [
            'isTeamAdmin' => auth()->user()->isAdminOfTeam(ResourceOperationTargets::teamId($this->resource)),
        ]);
    }
}

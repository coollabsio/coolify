<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Project\CloneEnvironment;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Project;
use App\Models\Server;
use App\Services\SecretManagers\ResourceSecretManager;
use App\Support\ProjectBreadcrumbs;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the clone page of an environment (Livewire\Project\CloneMe). The page picks the
 * destination and the options in the browser; store() clones like CloneMe::clone().
 */
class EnvironmentCloneController extends Controller
{
    use ToastsHandledErrors;

    /**
     * Same lookup as Livewire CloneMe::mount(): a project of the current team and its environment, and the servers of
     * the project team that may host the clones. The route middleware (can.create.resources) has checked the user.
     */
    public function show(string $project_uuid, string $environment_uuid): Response
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->firstOrFail();
        $servers = Server::query()
            ->where('team_id', $project->team_id)
            ->get()
            ->reject(fn ($server) => $server->isBuildServer())
            ->filter(fn ($server) => Gate::allows('placeResource', $server))
            ->values();

        $destinations = [];
        foreach ($servers->sortBy('id') as $server) {
            foreach ($server->destinations() as $destination) {
                $destinations[] = ['uuid' => $destination->uuid, 'name' => $destination->name, 'serverName' => $server->name];
            }
        }

        $resource = fn (string $type) => fn ($item): array => ['name' => $item->name, 'type' => $type, 'description' => $item->description ?: null];

        return Inertia::render('Project/Clone', [
            'title' => str($project->name)->limit(10).' > Clone | Coolify',
            'project' => ['name' => $project->name],
            'environment' => ['name' => $environment->name],
            'newName' => (string) str(clone_resource_name($project->name, new_public_id()))->slug(),
            'destinations' => $destinations,
            'resources' => [
                ...$environment->applications->sortBy('name')->map($resource('Application'))->values()->all(),
                ...$environment->databases()->sortBy('name')->map($resource('Database'))->values()->all(),
                ...$environment->services->sortBy('name')->map($resource('Service'))->values()->all(),
            ],
            'omittedSources' => Gate::allows('update', $project) ? app(ResourceSecretManager::class)->sourcesOmittedByClone($environment) : [],
            'cloneUrl' => route('project.clone-me.store', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid], absolute: false),
            'breadcrumbs' => ProjectBreadcrumbs::forEnvironment($project, $environment),
        ]);
    }

    /**
     * Clone to environment / Clone to project (Livewire clone($type)): `update` on the project, the rules of the form,
     * then CloneEnvironment (which checks the type, the volume sources, and the destination). Like Livewire, a failure
     * (also a validation error) is an error toast.
     *
     * @return JsonResponse {redirect} (the new environment), or 422 {message}
     */
    public function store(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $project = Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $project_uuid)
            ->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->first();
        $type = $request->input('type');
        $newName = $request->input('newName');
        $destination = $request->input('selectedDestination');

        try {
            $this->authorize('update', $project);
            Validator::make(['selectedDestination' => $destination, 'newName' => $newName], CloneEnvironment::rules(), CloneEnvironment::messages())->validate();
            if (! in_array($type, ['environment', 'project'], true) || ! is_string($destination)) {
                throw new \Exception('Invalid clone request.');
            }
            [$clonedProject, $clonedEnvironment] = CloneEnvironment::run(
                $request->user(),
                $project,
                $environment,
                $type,
                (string) $newName,
                $destination,
                $request->boolean('cloneVolumeData'),
            );
        } catch (\Exception $e) {
            return response()->json(['message' => $this->handledErrorText($e)], 422);
        }

        return response()->json(['redirect' => route('project.resource.index', [
            'project_uuid' => $clonedProject->uuid,
            'environment_uuid' => $clonedEnvironment->uuid,
        ], absolute: false)]);
    }
}

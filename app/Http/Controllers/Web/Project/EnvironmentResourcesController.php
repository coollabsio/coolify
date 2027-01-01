<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Project\ListEnvironmentResources;
use App\Http\Controllers\Controller;
use App\Models\Environment;
use App\Models\Project;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use App\Support\ProjectBreadcrumbs;
use App\Support\RemembersCanvasView;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the resource list of an environment (Livewire\Project\Resource\Index). The page
 * searches, filters, sorts, and pages the rows in the browser, and loads them again when a status changes.
 */
class EnvironmentResourcesController extends Controller
{
    use RemembersCanvasView;

    /**
     * Same lookup as the Livewire mount(): a project of the current team (SwitchToResourceTeam has switched to the team
     * of the project when the user is a member of it) and its environment, else 404. The canvas opens when the user
     * left it there.
     */
    public function show(Request $request, string $project_uuid, string $environment_uuid): Response|RedirectResponse
    {
        [$project, $environment] = $this->find($project_uuid, $environment_uuid);

        if ($this->prefersCanvasView('environment')) {
            return redirect()->route('project.environment.canvas', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid]);
        }

        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];
        $configStatus = ListEnvironmentResources::configStatus($environment);

        return Inertia::render('Project/Resources', [
            'title' => str($environment->name)->limit(10).' > Resources | Coolify',
            'project' => [
                'uuid' => $project->uuid,
                'name' => $project->name,
                'url' => route('project.show', ['project_uuid' => $project->uuid], absolute: false),
            ],
            'environment' => [
                'uuid' => $environment->uuid,
                'name' => $environment->name,
                'editUrl' => Gate::allows('update', $project) ? route('project.environment.edit', $parameters, absolute: false) : null,
                'sharedVariablesUrl' => route('shared-variables.environment.show', $parameters, absolute: false),
                'createResourceUrl' => Gate::allows('createAnyResource', [$environment]) ? route('project.resource.create', $parameters, absolute: false) : null,
                'listUrl' => route('project.resource.index', $parameters, absolute: false),
                'canvasUrl' => route('project.environment.canvas', $parameters, absolute: false),
                'configStatus' => $configStatus,
                'configUrl' => EnvironmentConfigurationPage::url($environment, absolute: false),
            ],
            'resources' => $this->rows($project, $environment, $configStatus),
            'viewMode' => $this->listView('environment', 'table'),
            'listViewUrl' => route('shell.list-view', ['page' => 'environment'], absolute: false),
            'resourcesUrl' => route('project.resource.index.rows', ['environment_uuid' => $environment->uuid], absolute: false),
            'breadcrumbs' => ProjectBreadcrumbs::forEnvironment($project, $environment),
        ]);
    }

    /**
     * The rows again, after a status change (ApplicationStatusChanged, ServiceStatusChanged, DatabaseStatusChanged).
     * Its route has no project UUID, so the request never switches the session team (SwitchToResourceTeam): an
     * environment of another team than the session team is not found.
     *
     * @return JsonResponse {resources: list<array<string, mixed>>}
     */
    public function resources(string $environment_uuid): JsonResponse
    {
        $environment = Environment::query()
            ->where('uuid', $environment_uuid)
            ->whereRelation('project', 'team_id', currentTeam()->id)
            ->firstOrFail();

        return response()->json(['resources' => $this->rows($environment->project, $environment, ListEnvironmentResources::configStatus($environment))]);
    }

    /**
     * @return array{0: Project, 1: Environment}
     */
    private function find(string $projectUuid, string $environmentUuid): array
    {
        $project = currentTeam()->projects()->where('uuid', $projectUuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environmentUuid)->firstOrFail();

        return [$project, $environment];
    }

    /**
     * ListEnvironmentResources::rows() with the logo of each resource (components/resource-logo.blade.php).
     *
     * @param  array<string, mixed>|null  $configStatus  ListEnvironmentResources::configStatus() of the environment
     * @return list<array<string, mixed>>
     */
    private function rows(Project $project, Environment $environment, ?array $configStatus): array
    {
        $logo = fn ($item): array => ['logo' => resource_logo($item), 'icon' => ListEnvironmentResources::icon($item)];

        return [
            ...ListEnvironmentResources::rows(
                ListEnvironmentResources::run($environment, $project->uuid, absolute: false),
                $logo,
                ListEnvironmentResources::configLinked($configStatus),
            ),
            ...ListEnvironmentResources::clusterRows($environment, $project->uuid, $logo, absolute: false),
        ];
    }
}

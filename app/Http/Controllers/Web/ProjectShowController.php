<?php

namespace App\Http\Controllers\Web;

use App\Actions\Project\CreateEnvironment;
use App\Actions\Project\ListProjectEnvironments;
use App\Http\Controllers\Controller;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Project;
use App\Support\ProjectBreadcrumbs;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the project page (Livewire\Project\Show) and its "New Environment" modal
 * (Livewire\Concerns\CreatesEnvironments).
 */
class ProjectShowController extends Controller
{
    use RemembersCanvasView;

    /**
     * Same lookup as Livewire\Project\Show::mount(): a project of the current team (SwitchToResourceTeam has switched to
     * the team of the project when the user is a member of it), else 404. The canvas opens when the user left it there.
     */
    public function show(Request $request, string $project_uuid): Response|RedirectResponse
    {
        $project = ListProjectEnvironments::run($project_uuid, currentTeam()->id);

        if ($this->prefersCanvasView('project')) {
            return redirect()->route('project.canvas', ['project_uuid' => $project->uuid]);
        }

        return $this->render($request, $project);
    }

    /**
     * Same authorization as CreatesEnvironments::submit(): `update` on the project that the page shows. The project is
     * looked up in the teams of the user (404 for another team), not in the session team, like the Livewire component
     * that keeps the project it mounted after a team switch in another tab.
     */
    public function storeEnvironment(Request $request, string $project_uuid): RedirectResponse|Response
    {
        $project = Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $project_uuid)
            ->firstOrFail();

        try {
            $this->authorize('update', $project);
            $environment = CreateEnvironment::run($project, [
                'name' => $request->input('name'),
                'description' => $request->input('description'),
            ]);
        } catch (\Throwable $e) {
            // Like Livewire (handleError()), a failure, also a validation or authorization error, is only an error toast.
            return $this->failed($request, $project, $e instanceof UniqueConstraintViolationException
                ? 'Duplicate entry found. Please use a different name.'
                : $e->getMessage());
        }

        return redirect()->route('project.resource.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
        ]);
    }

    private function render(Request $request, Project $project): Response
    {
        $user = $request->user();

        return Inertia::render('Project/Show', [
            'title' => str($project->name)->limit(10).' > Environments | Coolify',
            'project' => [
                'uuid' => $project->uuid,
                'name' => $project->name,
                'editUrl' => $user->can('update', $project) ? route('project.edit', ['project_uuid' => $project->uuid], absolute: false) : null,
                'listUrl' => route('project.show', ['project_uuid' => $project->uuid], absolute: false),
                'canvasUrl' => route('project.canvas', ['project_uuid' => $project->uuid], absolute: false),
            ],
            'environments' => ListProjectEnvironments::rows($project, $user, absolute: false),
            'viewMode' => $this->listView('project', 'grid'),
            'createEnvironmentUrl' => $user->can('update', $project) ? route('project.environment.store', ['project_uuid' => $project->uuid], absolute: false) : null,
            'listViewUrl' => route('shell.list-view', ['page' => 'project'], absolute: false),
            'breadcrumbs' => ProjectBreadcrumbs::forProject($project),
        ]);
    }

    /**
     * Answers the failed submit with the page itself and an error toast (see StorageController::failed()).
     */
    private function failed(Request $request, Project $project, string $message): Response
    {
        Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request, $project));

        $project = ListProjectEnvironments::run($project->uuid, $project->team_id);

        return $this->render($request, $project);
    }

    /**
     * The project page with the query of the page that sent the form (for example ?ui=svelte), so the browser keeps its URL.
     */
    private function pageUrl(Request $request, Project $project): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('project.show', ['project_uuid' => $project->uuid], absolute: false).($query ? '?'.$query : '');
    }
}

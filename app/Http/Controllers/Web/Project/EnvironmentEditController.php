<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Project\DeleteEnvironment;
use App\Actions\Project\UpdateEnvironment;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Environment;
use App\Models\Project;
use App\Services\ProjectConfig\ConfigSyncStatus;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use App\Support\ProjectBreadcrumbs;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the environment settings page (Livewire\Project\EnvironmentEdit) with its delete
 * dialog (Livewire\Project\DeleteEnvironment). Like Livewire, every failure (also a validation error) is an error toast.
 */
class EnvironmentEditController extends Controller
{
    use ToastsHandledErrors;

    /**
     * Same lookup as Livewire EnvironmentEdit::mount(): a project of the current team and its environment, else 404.
     * The route middleware (can.update.resource) has checked `update` on the environment.
     */
    public function show(string $project_uuid, string $environment_uuid): Response
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->firstOrFail();

        return $this->page($project, $environment);
    }

    /** Save (Livewire submit()): `update` on the environment, then UpdateEnvironment. Livewire reloads the page after it. */
    public function update(Request $request, string $project_uuid, string $environment_uuid): Response
    {
        [$project, $environment] = $this->find($request, $project_uuid, $environment_uuid);
        $input = ['name' => $request->input('name'), 'description' => $request->input('description')];
        try {
            $this->authorize('update', $environment);
            UpdateEnvironment::run($environment, $input);
        } catch (\Throwable $e) {
            Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]);
            Inertia::resolveUrlUsing(fn (): string => ProjectEditController::pageUrl($request, $this->url($project, $environment)));

            return $this->page($project, $environment, $input);
        }

        Inertia::resolveUrlUsing(fn (): string => ProjectEditController::pageUrl($request, $this->url($project, $environment)));

        return $this->page($project, $environment->fresh());
    }

    /**
     * Delete environment (Livewire DeleteEnvironment::delete(), the ModalConfirmation contract): `delete` on the
     * environment, then DeleteEnvironment. An environment with resources stays, with an error toast.
     *
     * @return JsonResponse {redirect} or {toast}
     */
    public function destroy(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$project, $environment] = $this->find($request, $project_uuid, $environment_uuid);
        try {
            $this->authorize('delete', $environment);
            $error = DeleteEnvironment::run($environment);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]]);
        }
        if ($error !== null) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $error]]);
        }

        return response()->json(['redirect' => route('project.show', ['project_uuid' => $project->uuid], absolute: false)]);
    }

    /**
     * The project and the environment of the page, in the teams of the user (404 for another team), not in the session
     * team: like the Livewire component, the page keeps the environment that it opened after a team switch in another tab.
     *
     * @return array{0: Project, 1: Environment}
     */
    private function find(Request $request, string $projectUuid, string $environmentUuid): array
    {
        $project = Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $projectUuid)
            ->firstOrFail();

        return [$project, $project->environments()->where('uuid', $environmentUuid)->firstOrFail()];
    }

    private function url(Project $project, Environment $environment): string
    {
        return route('project.environment.edit', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid], absolute: false);
    }

    /**
     * @param  array<string, mixed>|null  $values  the submitted values after a failed save (the Livewire properties keep them)
     */
    private function page(Project $project, Environment $environment, ?array $values = null): Response
    {
        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];

        return Inertia::render('Project/EnvironmentEdit', [
            'title' => str($environment->name)->limit(10).' > Edit | Coolify',
            'project' => ['uuid' => $project->uuid, 'name' => $project->name],
            'environment' => [
                'uuid' => $environment->uuid,
                'name' => $environment->name,
                'description' => $environment->description,
            ],
            'values' => $values,
            'canUpdate' => Gate::allows('update', $environment),
            'canDelete' => Gate::allows('delete', $environment),
            'cloneUrl' => Gate::allows('createAnyResource') ? route('project.clone-me', $parameters, absolute: false) : null,
            'urls' => [
                'update' => route('project.environment.update', $parameters, absolute: false),
                'destroy' => route('project.environment.destroy', $parameters, absolute: false),
            ],
            'breadcrumbs' => ProjectBreadcrumbs::forEnvironment($project, $environment),
            // The "Config as code" section: the coolify.json sync state, null when no file is connected.
            'configStatus' => ConfigSyncStatus::forEnvironment($environment),
            'configUrl' => EnvironmentConfigurationPage::url($environment, absolute: false),
        ]);
    }
}

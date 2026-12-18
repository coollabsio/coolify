<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Project\DeleteProject;
use App\Actions\Project\UpdateProject;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Project;
use App\Services\ProjectIconStorageService;
use App\Support\ProjectBreadcrumbs;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the project settings page (Livewire\Project\Edit) with its delete dialog
 * (Livewire\Project\DeleteProject). Like Livewire, every failure (also a validation error) is an error toast.
 */
class ProjectEditController extends Controller
{
    use ToastsHandledErrors;

    /**
     * Same lookup as Livewire Edit::mount(): a project of the current team, else 404. The route middleware
     * (can.update.resource) has checked `update` on the project.
     */
    public function show(string $project_uuid): Response
    {
        $project = Project::where('team_id', currentTeam()->id)->where('uuid', $project_uuid)->firstOrFail();

        return $this->page($project);
    }

    /** Save (Livewire submit()): `update` on the project, then UpdateProject. */
    public function update(Request $request, string $project_uuid): Response
    {
        $project = $this->project($request, $project_uuid);
        $input = ['name' => $request->input('name'), 'description' => $request->input('description')];
        try {
            $this->authorize('update', $project);
            UpdateProject::run($project, $input);
        } catch (\Throwable $e) {
            return $this->respond($request, $project, ['error', $this->handledErrorText($e)], $input);
        }

        return $this->respond($request, $project->fresh(), ['success', 'Project updated.']);
    }

    /** Icon > Browse… (Livewire uploadIcon()): the browser sends the 256 px JPEG that it made. */
    public function storeIcon(Request $request, string $project_uuid, ProjectIconStorageService $iconStorage): Response
    {
        $project = $this->project($request, $project_uuid);
        try {
            $this->authorize('update', $project);
            Validator::make($request->only('icon'), [
                'icon' => ['required', 'image', 'mimes:jpg,jpeg,png,webp', 'max:5120', 'dimensions:max_width=6000,max_height=6000'],
            ])->validate();
            /** @var UploadedFile $icon */
            $icon = $request->file('icon');
            $iconStorage->storeProject($project, $icon);
        } catch (\Throwable $e) {
            return $this->respond($request, $project, ['error', $this->handledErrorText($e)]);
        }

        return $this->respond($request, $project->fresh(), ['success', 'Project icon updated.']);
    }

    /** Icon > Remove (Livewire removeIcon()). */
    public function destroyIcon(Request $request, string $project_uuid, ProjectIconStorageService $iconStorage): Response
    {
        $project = $this->project($request, $project_uuid);
        try {
            $this->authorize('update', $project);
            $iconStorage->deleteProject($project);
        } catch (\Throwable $e) {
            return $this->respond($request, $project, ['error', $this->handledErrorText($e)]);
        }

        return $this->respond($request, $project->fresh(), ['success', 'Project icon removed.']);
    }

    /**
     * Delete project (Livewire DeleteProject::delete(), the ModalConfirmation contract): `delete` on the project, then
     * DeleteProject. A project with resources stays, with an error toast.
     *
     * @return JsonResponse {redirect} or {toast}
     */
    public function destroy(Request $request, string $project_uuid): JsonResponse
    {
        $project = $this->project($request, $project_uuid);
        try {
            $this->authorize('delete', $project);
            $error = DeleteProject::run($project);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]]);
        }
        if ($error !== null) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $error]]);
        }

        return response()->json(['redirect' => route('project.index', absolute: false)]);
    }

    /**
     * The project of the page, in the teams of the user (404 for another team), not in the session team: like the
     * Livewire component, the page keeps the project that it opened after a team switch in another tab.
     */
    private function project(Request $request, string $projectUuid): Project
    {
        return Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $projectUuid)
            ->firstOrFail();
    }

    /**
     * @param  array<string, mixed>|null  $values  the submitted values after a failed save (the Livewire properties keep them)
     */
    private function page(Project $project, ?array $values = null): Response
    {
        return Inertia::render('Project/Edit', [
            'title' => str($project->name)->limit(10).' > Edit | Coolify',
            'project' => [
                'uuid' => $project->uuid,
                'name' => $project->name,
                'description' => $project->description,
                'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
            ],
            'values' => $values,
            'urls' => [
                'update' => route('project.edit.update', ['project_uuid' => $project->uuid], absolute: false),
                'icon' => route('project.icon.store', ['project_uuid' => $project->uuid], absolute: false),
                'destroy' => route('project.destroy', ['project_uuid' => $project->uuid], absolute: false),
            ],
            'breadcrumbs' => ProjectBreadcrumbs::forProject($project),
        ]);
    }

    /**
     * The page itself with the toast of the action, at the URL of the page that sent the form (for example ?ui=svelte).
     *
     * @param  array{0: 'success'|'error', 1: string}  $toast
     * @param  array<string, mixed>|null  $values
     */
    private function respond(Request $request, Project $project, array $toast, ?array $values = null): Response
    {
        Inertia::flash('toast', ['type' => $toast[0], 'title' => $toast[0] === 'success' ? 'Success' : 'Error', 'description' => e($toast[1])]);
        Inertia::resolveUrlUsing(fn (): string => self::pageUrl($request, route('project.edit', ['project_uuid' => $project->uuid], absolute: false)));

        return $this->page($project, $values);
    }

    /**
     * $path with the query of the page that sent the form (for example ?ui=svelte), so the browser keeps its URL.
     */
    public static function pageUrl(Request $request, string $path): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return $path.($query ? '?'.$query : '');
    }
}

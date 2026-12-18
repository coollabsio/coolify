<?php

namespace App\Http\Controllers\Web;

use App\Actions\Project\CreateProject;
use App\Actions\Project\ListProjects;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Dashboard\DashboardController;
use App\Models\Project;
use App\Support\RemembersCanvasView;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as SymfonyResponse;

/**
 * The Svelte (Inertia) version of the project list (Livewire\Project\Index) and its "New Project" form
 * (Livewire\Project\AddEmpty).
 */
class ProjectController extends Controller
{
    use RemembersCanvasView;

    public function index(): Response|SymfonyResponse
    {
        // Like Livewire\Project\Index::mount(): the canvas opens again when the user left the list on it.
        if ($this->prefersCanvasView('projects')) {
            return redirect()->route('project.canvas.index');
        }

        $user = auth()->user();

        return Inertia::render('Project/Index', [
            'title' => 'Projects | Coolify',
            'projects' => ListProjects::run()
                ->map(fn (Project $project): array => ListProjects::item($project, $user, absolute: false))
                ->values(),
            'viewMode' => $this->listView('projects', 'grid'),
            'canCreate' => Gate::allows('createAnyResource'),
            'urls' => [
                'store' => route('project.index.store', absolute: false),
                'saveView' => route('shell.list-view', ['page' => 'projects'], absolute: false),
                'canvas' => route('project.canvas.index', absolute: false),
                'onboarding' => route('onboarding', absolute: false),
            ],
        ]);
    }

    /**
     * Same authorization and error handling as Livewire\Project\AddEmpty::submit(): every failure, also a
     * validation error or a missing permission, is an error toast. CreateProject validates and creates the project.
     */
    public function store(Request $request): RedirectResponse|Response|SymfonyResponse
    {
        try {
            $this->authorize('create', Project::class);
            $project = CreateProject::run($request->only(['name', 'description']), currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->failed($request, $this->errorMessage($e));
        }

        return redirect()->to(CreateProject::redirectRoute($project));
    }

    /**
     * handleError(): the toast text of an exception (a duplicate name or a rate limit, not the raw exception text).
     */
    private function errorMessage(\Throwable $e): string
    {
        try {
            return handleError($e);
        } catch (\Throwable $thrown) {
            return $thrown->getMessage();
        }
    }

    /**
     * Answers the failed submit with the page that sent the form (the dashboard or the project list) instead of a
     * redirect back (see StorageController::failed()), so the dialog stays open with its values and shows the toast
     * that the Livewire 'error' event shows.
     */
    private function failed(Request $request, string $message): Response|SymfonyResponse
    {
        Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        $fromDashboard = $this->refererPath($request) === route('dashboard', absolute: false);
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request, $fromDashboard ? 'dashboard' : 'project.index'));

        return $fromDashboard ? app(DashboardController::class)->show($request) : $this->index();
    }

    /**
     * The path of the page that sent the form, when it is a page of this instance.
     */
    private function refererPath(Request $request): ?string
    {
        $referer = (string) $request->headers->get('referer');

        return parse_url($referer, PHP_URL_HOST) === $request->getHost() ? (parse_url($referer, PHP_URL_PATH) ?: '/') : null;
    }

    /**
     * The page with the query of the page that sent the form (for example ?ui=svelte), so the browser keeps its URL.
     */
    private function pageUrl(Request $request, string $route): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route($route, absolute: false).($query ? '?'.$query : '');
    }
}

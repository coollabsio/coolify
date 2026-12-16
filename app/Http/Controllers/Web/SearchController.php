<?php

namespace App\Http\Controllers\Web;

use App\Actions\Project\CreateProject;
use App\Actions\Search\BuildCreatableItems;
use App\Actions\Search\BuildSearchIndex;
use App\Actions\Search\ResourceCreationTargets;
use App\Actions\Team\CreateTeam;
use App\Http\Controllers\Controller;
use App\Models\Project;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;

/**
 * The global search (command palette) of the Svelte page shell, resources/js/inertia/components/shell/GlobalSearch/.
 * The Svelte version of Livewire\GlobalSearch: the palette loads its items when it opens, and asks for each step
 * of "new resource" (server, destination, project, environment). All data is of the session team.
 */
class SearchController extends Controller
{
    /**
     * Livewire: openSearchModal().
     */
    public function index(Request $request): JsonResponse
    {
        return response()->json([
            'searchable' => BuildSearchIndex::run($request->user()),
            'creatable' => BuildCreatableItems::run($request->user()),
            'developerCommands' => app()->environment('local'),
            'urls' => [
                'vulnerabilities' => route('vulnerabilities'),
                'serverCreate' => route('server.create', absolute: false),
                'canvas' => route('deploy-canvas', absolute: false),
                // The dialogs of these items are Livewire forms; the palette opens the page that has the form.
                'storage' => route('storage.index', absolute: false),
                'privateKey' => route('security.private-key.index', absolute: false),
                'source' => route('source.all', absolute: false),
            ],
        ]);
    }

    /**
     * Livewire: loadServers(). The servers the user may place a resource on.
     */
    public function servers(ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');

        return response()->json($targets->servers());
    }

    /**
     * Livewire: loadDestinations().
     */
    public function destinations(Request $request, ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');
        $validated = $request->validate(['server' => ['required', 'integer', 'min:0']]);

        return response()->json($targets->destinations((int) $validated['server']));
    }

    /**
     * Livewire: loadProjects().
     */
    public function projects(ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');

        return response()->json($targets->projects());
    }

    /**
     * Livewire: loadEnvironments(). 404 for a project outside the session team.
     */
    public function environments(Request $request, ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');
        $validated = $request->validate(['project' => ['required', 'string', 'max:255']]);

        $result = $targets->environments($validated['project']);
        abort_if($result === null, 404);

        return response()->json($result);
    }

    /**
     * Livewire: completeResourceCreation(). Remembers the choices for the creation page and returns its URL.
     */
    public function choose(Request $request, ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'server' => ['required', 'integer', 'min:0'],
            'destination' => ['required', 'string', 'max:255'],
            'project' => ['required', 'string', 'max:255'],
            'environment' => ['required', 'string', 'max:255'],
        ]);

        $parameters = $targets->choose(
            $request->user(),
            $validated['type'],
            (int) $validated['server'],
            $validated['destination'],
            $validated['project'],
            $validated['environment'],
        );
        if ($parameters === null) {
            return response()->json(['message' => ResourceCreationTargets::CHOICE_NOT_FOUND_MESSAGE], 404);
        }

        return response()->json(['redirect' => route('project.resource.create', $parameters, absolute: false)]);
    }

    /**
     * The "New project" dialog of the palette (Livewire\Project\AddEmpty). Errors are a message for the error
     * toast, as there.
     */
    public function storeProject(Request $request): JsonResponse
    {
        Gate::authorize('create', Project::class);

        try {
            $project = CreateProject::run($request->only(['name', 'description']), currentTeam()->id);
        } catch (ValidationException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        return response()->json(['redirect' => CreateProject::redirectRoute($project)]);
    }

    /**
     * The "New team" dialog of the palette and of the team switcher (Livewire\Team\Create).
     */
    public function storeTeam(Request $request): JsonResponse
    {
        try {
            CreateTeam::run($request->user(), $request->only(['name', 'description']));
        } catch (ValidationException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        return response()->json(['redirect' => route('team.index', absolute: false)]);
    }
}

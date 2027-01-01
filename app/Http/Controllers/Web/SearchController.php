<?php

namespace App\Http\Controllers\Web;

use App\Actions\Project\CreateProject;
use App\Actions\Project\NewResource\CreatePendingResource;
use App\Actions\Search\BuildCreatableItems;
use App\Actions\Search\BuildSearchIndex;
use App\Actions\Search\ResourceCreationTargets;
use App\Actions\Team\CreateTeam;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\PrivateKeyController;
use App\Http\Controllers\Web\Source\SourceController;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Support\ClusterSearchItems;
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
            // The settings pages of cluster entries, by entry type (App\Support\ClusterSearchItems).
            'clusterPages' => (object) (nodesEnabled() ? ClusterSearchItems::pageRegistry() : []),
            'developerCommands' => app()->environment('local'),
            'urls' => [
                'vulnerabilities' => route('vulnerabilities'),
                'serverCreate' => route('server.create', absolute: false),
                'canvas' => route('deploy-canvas', absolute: false),
                'clusterServerCreate' => route('node.onboarding', absolute: false),
            ],
        ]);
    }

    /**
     * The props of a create dialog of the palette ("New S3 storage", "New private key", "New GitHub app"), loaded
     * when the dialog opens (the lazy Livewire forms storage.create, security.private-key.create, and
     * source.github.create). Only users who may create the record get the form: the policy that its submit checks.
     */
    public function createForm(Request $request, string $type): JsonResponse
    {
        return response()->json(match ($type) {
            'storage' => $this->storageForm(),
            'private-key' => $this->privateKeyForm(),
            default => $this->githubForm($request),
        });
    }

    /**
     * @return array<string, mixed>
     */
    private function storageForm(): array
    {
        Gate::authorize('create', S3Storage::class);
        $storage = app(StorageController::class);

        return ['create' => $storage->createProps(), 'privateKeys' => $storage->privateKeyOptions(currentTeam()->id)];
    }

    /**
     * @return array<string, mixed>
     */
    private function privateKeyForm(): array
    {
        Gate::authorize('create', PrivateKey::class);

        return ['create' => PrivateKeyController::createProps()];
    }

    /**
     * @return array<string, mixed>
     */
    private function githubForm(Request $request): array
    {
        Gate::authorize('create', GithubApp::class);
        $forms = app(SourceController::class)->createForms($request);

        return ['teamId' => $forms['teamId'], 'form' => $forms['github']];
    }

    /**
     * Livewire: loadServers(). The servers the user may place a resource on, and the clusters and cluster servers that
     * the type can run on.
     */
    public function servers(Request $request, ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');
        $validated = $request->validate(['type' => ['nullable', 'string', 'max:255']]);

        return response()->json([...$targets->servers(), 'clusterTargets' => $targets->clusterTargets((string) ($validated['type'] ?? ''))]);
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
     * Finish the palette selection in the same request as the resource picker.
     */
    public function choose(Request $request, ResourceCreationTargets $targets): JsonResponse
    {
        Gate::authorize('createAnyResource');
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'clusterTarget' => ['nullable', 'array:kind,uuid'],
            'clusterTarget.kind' => ['required_with:clusterTarget', 'string', 'in:cluster,server'],
            'clusterTarget.uuid' => ['required_with:clusterTarget', 'string', 'max:255'],
            'server' => ['required_without:clusterTarget', 'integer', 'min:0'],
            'destination' => ['required_without:clusterTarget', 'string', 'max:255'],
            'project' => ['required', 'string', 'max:255'],
            'environment' => ['required', 'string', 'max:255'],
        ]);

        if (isset($validated['clusterTarget'])) {
            $parameters = $targets->chooseClusterTarget($validated['type'], $validated['clusterTarget']['kind'], $validated['clusterTarget']['uuid'], $validated['project'], $validated['environment']);

            // The creation page checks the choice again, and creates a type without a form at once (CreatePendingResource).
            return $parameters === null
                ? response()->json(['message' => ResourceCreationTargets::CHOICE_NOT_FOUND_MESSAGE], 404)
                : response()->json(['redirect' => route('project.resource.create', $parameters, absolute: false)]);
        }

        $target = $targets->resolve(
            $request->user(),
            $validated['type'],
            (int) $validated['server'],
            $validated['destination'],
            $validated['project'],
            $validated['environment'],
        );
        if ($target === null) {
            return response()->json(['message' => ResourceCreationTargets::CHOICE_NOT_FOUND_MESSAGE], 404);
        }

        return response()->json(['redirect' => CreatePendingResource::fromSelection($validated['type'], ...$target)]);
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

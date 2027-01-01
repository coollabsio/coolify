<?php

namespace App\Http\Controllers\Web\Tags;

use App\Actions\Tag\CreateTag;
use App\Actions\Tag\ListTags;
use App\Actions\Tag\LoadTagDeployments;
use App\Actions\Tag\RedeployTagResources;
use App\Actions\Tag\ToggleTagOnResource;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\Tag;
use App\Services\TagCanvas;
use App\Support\CanvasBreadcrumbs;
use App\Support\RemembersCanvasView;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as SymfonyResponse;

/**
 * The Svelte (Inertia) version of the tags page (Livewire\Tags\Show): the tag list, and one tag with its webhook,
 * resources, and active deployments. The route has the access.team-wide middleware; every endpoint looks the tag up
 * in the tags of the current team, like the Livewire mount().
 */
class TagController extends Controller
{
    use RemembersCanvasView;

    public function show(Request $request, ?string $tagName = null): Response|RedirectResponse|SymfonyResponse
    {
        if (str($tagName)->isEmpty() && $this->prefersCanvasView('tags')) {
            return redirect()->route('tags.canvas');
        }

        $tags = ListTags::run(currentTeam()->id);
        if (str($tagName)->isEmpty()) {
            return $this->renderList($tags);
        }

        $tag = $tags->firstWhere('name', $tagName);
        if (! $tag) {
            return redirect()->route('tags.show');
        }

        return $this->renderTag($request, $tag, $tags);
    }

    /**
     * Same authorization and errors as Livewire\Concerns\CreatesTags::createTag(): a validation error shows under the
     * field, any other error is a toast.
     */
    public function store(Request $request): RedirectResponse|Response|SymfonyResponse
    {
        try {
            $this->authorize('create', Tag::class);
            $tag = CreateTag::run($request->input('newTagName'), currentTeam()->id);
        } catch (ValidationException $e) {
            return $this->failedList($request, null, collect($e->errors())->map(fn (array $messages): string => (string) $messages[0])->all());
        } catch (\Throwable $e) {
            return $this->failedList($request, userErrorMessage($e));
        }

        return redirect()->route('tags.show', ['tagName' => $tag->name]);
    }

    /**
     * The "Active deployments" table (wire:poll="getDeployments" of the Livewire page), polled every 2 s.
     */
    public function deployments(string $tagName): JsonResponse
    {
        $tag = $this->tag($tagName);

        return response()->json(['deployments' => $this->deploymentRows($tag)]);
    }

    /**
     * The resources of the "Connect to resources" modal (loaded when it opens, like Livewire openConnectResources()).
     */
    public function resources(string $tagName): JsonResponse
    {
        $tag = $this->tag($tagName);

        return response()->json(['groups' => $this->connectable($tag)]);
    }

    /**
     * A checkbox of "Connect to resources" (Livewire toggleResource()): `update` on the resource (ToggleTagOnResource).
     */
    public function toggleResource(Request $request, string $tagName): JsonResponse
    {
        $tag = $this->tag($tagName);
        $uuid = $request->input('uuid');
        if (! is_string($uuid) || $uuid === '') {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => 'Resource not found.']], 422);
        }

        try {
            if (! ToggleTagOnResource::run($tag, $uuid)) {
                return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => 'Resource not found.']], 422);
            }
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e(userErrorMessage($e))]], $e instanceof AuthorizationException ? 403 : 500);
        }

        return response()->json(['groups' => $this->connectable($tag)]);
    }

    /**
     * "Delete this tag?" (Livewire deleteTag()): `delete` on the tag. The tag name is confirmed in the dialog.
     */
    public function destroy(string $tagName): JsonResponse
    {
        $tag = $this->tag($tagName);

        try {
            $this->authorize('delete', $tag);
            // taggables rows cascade-delete via FK on tag_id
            $tag->delete();
        } catch (\Throwable $e) {
            return $this->errorJson($e);
        }

        return response()->json(['redirect' => route('tags.show', absolute: false)]);
    }

    /**
     * "Redeploy all" (Livewire redeployAll()): `deploy` on every application and service of the tag (RedeployTagResources).
     */
    public function redeploy(string $tagName): JsonResponse
    {
        $tag = $this->tag($tagName);

        try {
            $result = RedeployTagResources::run($tag->applications()->get(), $tag->services()->get(), ...ListTags::clusterResources($tag));
        } catch (\Throwable $e) {
            return $this->errorJson($e);
        }

        if ($result['refused'] !== []) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Some applications were not deployed.', 'description' => implode('<br>', $result['refused'])]]);
        }

        return response()->json($result['started'] ? ['toast' => ['type' => 'success', 'title' => 'Mass deployment started.']] : (object) []);
    }

    /**
     * @param  Collection<int, Tag>  $tags
     */
    private function renderList($tags): Response
    {
        return Inertia::render('Tags/Show', [
            'title' => 'Tags | Coolify',
            'tags' => $tags->map(fn (Tag $tag): array => ListTags::item($tag, absolute: false))->values(),
            'tag' => null,
            'viewMode' => $this->listView('tags', 'grid'),
            'urls' => [
                'store' => Gate::allows('create', Tag::class) ? route('tags.store', absolute: false) : null,
                'saveView' => route('shell.list-view', ['page' => 'tags'], absolute: false),
                'canvas' => route('tags.canvas', absolute: false),
            ],
        ]);
    }

    /**
     * @param  Collection<int, Tag>  $tags
     */
    private function renderTag(Request $request, Tag $tag, $tags): Response
    {
        $applications = $tag->applications()->with('environment.project')->get();
        $services = $tag->services()->with('environment.project')->get();
        $resource = fn (Application|Service $item, string $type): array => [
            'uuid' => $item->uuid,
            'name' => $item->name,
            'href' => $item->link(),
            'context' => $item->project()->name.'/'.$item->environment->name,
            'description' => $item->description ?: $type,
            'logo' => resource_logo($item),
            'icon' => $item instanceof Application ? 'browser-code' : 'layers',
        ];
        [$clusterApplications, $clusterStacks] = ListTags::clusterResources($tag);
        $clusterResource = fn (NodeWorkload|NodeStack $item): array => [
            'uuid' => $item->uuid,
            'name' => $item->name,
            'href' => $item->link() ?? '#',
            'context' => $item->project?->name.'/'.$item->environment?->name,
            'description' => $item instanceof NodeStack ? 'Cluster stack' : ($item->isDatabase() ? 'Cluster database' : 'Cluster application'),
            'logo' => null,
            'icon' => $item instanceof NodeStack ? 'layers' : 'cluster',
        ];
        $parameters = ['tagName' => $tag->name];

        return Inertia::render('Tags/Show', [
            'title' => 'Tags | Coolify',
            'tags' => $tags->map(fn (Tag $item): array => ListTags::item($item, absolute: false))->values(),
            'tag' => [
                'name' => $tag->name,
                'webhook' => generateTagDeployWebhook($tag->name),
                'applicationCount' => $applications->count() + $clusterApplications->count(),
                'resources' => [
                    ...$applications->map(fn (Application $item): array => $resource($item, 'Application'))->all(),
                    ...$services->map(fn (Service $item): array => $resource($item, 'Service'))->all(),
                    ...$clusterApplications->concat($clusterStacks)->map($clusterResource)->all(),
                ],
                'canDelete' => $request->user()->can('delete', $tag),
            ],
            'deployments' => $this->deploymentRows($tag),
            'urls' => [
                'connectCanvas' => app(TagCanvas::class)->connectLink($tag),
                'deployments' => route('tags.deployments', $parameters, absolute: false),
                'resources' => route('tags.resources', $parameters, absolute: false),
                'toggleResource' => route('tags.resources.toggle', $parameters, absolute: false),
                'destroy' => route('tags.destroy', $parameters, absolute: false),
                'redeploy' => route('tags.redeploy', $parameters, absolute: false),
            ],
            'breadcrumbs' => CanvasBreadcrumbs::forTag($tag, Tag::ownedByCurrentTeam()->get()->unique('name')->values()),
        ]);
    }

    /**
     * A tag of the current team by name (the first one, like the Livewire page), else 404.
     */
    private function tag(string $tagName): Tag
    {
        $tag = ListTags::run(currentTeam()->id)->firstWhere('name', $tagName);
        abort_if(! $tag, 404);
        $this->authorize('view', $tag);

        return $tag;
    }

    /**
     * The active deployments in the order of their id, with the server grouping of the Livewire page (the client sorts).
     *
     * @return list<array{id: int, application_name: string|null, server_name: string|null, status: string, deployment_url: string|null}>
     */
    private function deploymentRows(Tag $tag): array
    {
        return LoadTagDeployments::sorted(LoadTagDeployments::run($tag->applications()->get()->pluck('id'), ...ListTags::clusterResources($tag)), null)
            ->map(fn (array $deployment): array => [
                'id' => (int) $deployment['id'],
                'application_name' => $deployment['application_name'] ?? null,
                'server_name' => $deployment['server_name'] ?? null,
                'status' => (string) $deployment['status'],
                'deployment_url' => $deployment['deployment_url'] ?? null,
            ])->values()->all();
    }

    /**
     * @return list<array{context: string, resources: list<array{uuid: string, name: string, tagged: bool, can_update: bool}>}>
     */
    private function connectable(Tag $tag): array
    {
        return ListTags::connectableResources($tag)
            ->map(fn ($resources, string $context): array => ['context' => $context, 'resources' => $resources->all()])
            ->values()->all();
    }

    /**
     * The error toast of Livewire handleError(). A 2xx answer, so the confirmation dialog closes like the Livewire one.
     */
    private function errorJson(\Throwable $e): JsonResponse
    {
        return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e(userErrorMessage($e))]]);
    }

    /**
     * The tag list itself with the toast or the field errors of the failed "New tag" form, under the URL of the page that
     * sent it (for example ?ui=svelte), instead of a redirect back.
     *
     * @param  array<string, string>  $errors
     */
    private function failedList(Request $request, ?string $message, array $errors = []): Response
    {
        if ($message !== null) {
            Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        }
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        Inertia::resolveUrlUsing(fn (): string => route('tags.show', absolute: false).($query ? '?'.$query : ''));

        $response = $this->renderList(ListTags::run(currentTeam()->id));

        return $errors === [] ? $response : $response->with('errors', $errors);
    }
}

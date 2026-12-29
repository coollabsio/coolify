<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\AddResourceTags;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Tag;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Tags section (Livewire Project\Shared\Tags) of applications, databases, services, and cluster resources:
 * components/resource/sections/Tags.svelte. The reference implementation of a section with mutation routes.
 */
class TagsSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.tags', 'project.database.tags', 'project.service.tags', 'project.cluster-application.tags', 'project.cluster-stack.tags'];
    }

    public static function component(): string
    {
        return 'Tags';
    }

    public static function props(Model $resource, Request $request): array
    {
        $canUpdate = Gate::allows('update', $resource);
        // In the order of the relation, like data_get($resource, 'tags') in the Livewire view.
        $assigned = $resource->tags()->get();
        $teamTags = Tag::visibleInTeam($request->user(), AddResourceTags::resourceTeamId($resource))->get();
        $parameters = $request->route()->parameters();
        $type = str($request->route()->getName())->after('project.')->before('.')->value();

        return [
            'canUpdate' => $canUpdate,
            'canCreateTags' => $request->user() !== null && AddResourceTags::canCreateTags($resource, $request->user()),
            'assigned' => $assigned->map(fn (Tag $tag): array => ['id' => $tag->id, 'name' => $tag->name])->values()->all(),
            // Livewire $filteredTags: the visible team tags that are not assigned. Only users who may update see them.
            'available' => $canUpdate
                ? $teamTags->reject(fn (Tag $tag): bool => $assigned->contains('id', $tag->id))->map(fn (Tag $tag): array => ['id' => $tag->id, 'name' => $tag->name])->values()->all()
                : [],
            'urls' => [
                'add' => route("project.{$type}.tags.add", $parameters, absolute: false),
                'attach' => route("project.{$type}.tags.attach", $parameters, absolute: false),
                'detach' => route("project.{$type}.tags.detach", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/tags', [self::class, 'add'])->name("project.{$type}.tags.add");
        Route::post('/tags/attach', [self::class, 'attach'])->name("project.{$type}.tags.attach");
        Route::post('/tags/detach', [self::class, 'detach'])->name("project.{$type}.tags.detach");
    }

    /**
     * Livewire Tags::submit().
     */
    public function add(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['newTags' => ['required', 'string', 'min:2']]);

        $errors = AddResourceTags::run($resource, $request->user(), (string) $request->input('newTags'));

        return SectionResponse::toasts($errors, ['saved' => true]);
    }

    /**
     * Livewire Tags::addTag(): assigns an existing tag of the team of the resource.
     */
    public function attach(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['id' => ['required', 'integer']]);

        $tag = Tag::visibleInTeam($request->user(), AddResourceTags::resourceTeamId($resource))->findOrFail($request->integer('id'));
        if ($resource->tags()->whereKey($tag->id)->exists()) {
            return SectionResponse::toasts([['error', 'Duplicate tags.', 'Tag <span class=\'dark:text-warning\'>'.e($tag->name).'</span> already added.']]);
        }
        $resource->tags()->attach($tag->id);

        return SectionResponse::success('Tag added.');
    }

    /**
     * Livewire Tags::deleteTag(). The tag stays, also without resources. Delete it on the Tags page.
     */
    public function detach(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['id' => ['required', 'integer']]);

        $resource->tags()->detach($request->integer('id'));

        return SectionResponse::success('Tag removed.');
    }
}

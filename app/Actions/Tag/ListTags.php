<?php

namespace App\Actions\Tag;

use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Tag;
use App\Services\TagCanvas;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The tags of a team with their resource counts, for the tags page (Livewire\Tags\Show and Web\Tags\TagController).
 */
class ListTags
{
    use AsAction;

    /**
     * @return Collection<int, Tag>
     */
    public function handle(int $teamId): Collection
    {
        return Tag::whereTeamId($teamId)->orderBy('name')
            ->withCount(nodesEnabled() ? ['applications', 'services', 'nodeWorkloads', 'nodeStacks'] : ['applications', 'services'])
            ->get()
            ->unique('name')
            ->sortBy('name')
            ->values();
    }

    /**
     * The cluster applications and databases, and the cluster stacks of a tag. Empty while Nodes are off.
     *
     * @return array{Collection<int, NodeWorkload>, Collection<int, NodeStack>}
     */
    public static function clusterResources(Tag $tag): array
    {
        return nodesEnabled() ? [$tag->nodeWorkloads()->get(), $tag->nodeStacks()->get()] : [collect(), collect()];
    }

    /**
     * One row of the tag list (grid and table).
     *
     * @return array{id: int, name: string, href: string, applicationsCount: int, servicesCount: int, resourceCount: int}
     */
    public static function item(Tag $tag, bool $absolute = true): array
    {
        // A cluster application counts as an application, a cluster stack as a service.
        $applicationsCount = (int) data_get($tag, 'applications_count', 0) + (int) data_get($tag, 'node_workloads_count', 0);
        $servicesCount = (int) data_get($tag, 'services_count', 0) + (int) data_get($tag, 'node_stacks_count', 0);

        return [
            'id' => $tag->id,
            'name' => $tag->name,
            'href' => route('tags.show', ['tagName' => $tag->name], $absolute),
            'applicationsCount' => $applicationsCount,
            'servicesCount' => $servicesCount,
            'resourceCount' => $applicationsCount + $servicesCount,
        ];
    }

    /**
     * Resources of the tag's team for the "Connect to resources" modal, by "Project / Environment".
     *
     * @return Collection<string, Collection<int, array{uuid: string, name: string, tagged: bool, can_update: bool}>>
     */
    public static function connectableResources(Tag $tag): Collection
    {
        return app(TagCanvas::class)->resources($tag->team_id)
            ->groupBy(fn ($resource) => $resource->environment->project->name.' / '.$resource->environment->name)
            ->sortKeys(SORT_NATURAL | SORT_FLAG_CASE)
            ->map(fn (Collection $resources) => $resources->map(fn ($resource) => [
                'uuid' => $resource->uuid,
                'name' => $resource->name,
                'tagged' => $resource->tags->contains('id', $tag->id),
                'can_update' => auth()->user()->can('update', $resource),
            ])->values());
    }
}

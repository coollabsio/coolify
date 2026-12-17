<?php

namespace App\Actions\Tag;

use App\Models\Tag;
use App\Services\TagCanvas;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Connect to resources" of a tag page (Livewire\Tags\Show::toggleResource() and Web\Tags\TagController::toggleResource()):
 * adds the tag to a resource of the tag's team, or removes it when the resource already has it.
 * Returns false when the uuid is not a resource of the tag's team.
 */
class ToggleTagOnResource
{
    use AsAction;

    /**
     * @throws AuthorizationException
     */
    public function handle(Tag $tag, string $uuid): bool
    {
        $resource = app(TagCanvas::class)->resources($tag->team_id)->get($uuid);
        if (! $resource) {
            return false;
        }
        Gate::authorize('update', $resource);

        if ($resource->tags->contains('id', $tag->id)) {
            $resource->tags()->detach($tag->id);
        } else {
            $resource->tags()->attach($tag->id);
        }

        return true;
    }
}

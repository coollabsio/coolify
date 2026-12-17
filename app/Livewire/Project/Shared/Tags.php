<?php

namespace App\Livewire\Project\Shared;

use App\Models\Tag;
use App\Models\Team;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

// Refactored ✅
class Tags extends Component
{
    use AuthorizesRequests;

    public $resource = null;

    #[Validate('required|string|min:2')]
    public string $newTags;

    public $tags = [];

    public $filteredTags = [];

    public function mount()
    {
        $this->loadTags();
    }

    public function loadTags()
    {
        $this->tags = $this->resourceTags()->get();
        $this->filteredTags = $this->tags->filter(function ($tag) {
            return ! $this->resource->tags->contains($tag);
        });
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->validate();
            $tags = str($this->newTags)->trim()->explode(' ');
            // team() of a cluster resource is a relation, so load the Team by its ID for the policy.
            $resourceTeam = Team::query()->find($this->resourceTeamId());
            $canCreateTags = $resourceTeam !== null && auth()->user()->can('create', [Tag::class, $resourceTeam]);
            foreach ($tags as $tag) {
                $tag = strtolower(strip_tags($tag));
                if (strlen($tag) < 2) {
                    $this->dispatch('error', 'Invalid tag.', "Tag <span class='dark:text-warning'>$tag</span> is invalid. Min length is 2.");

                    continue;
                }
                if ($this->resource->tags()->where('name', $tag)->exists()) {
                    $this->dispatch('error', 'Duplicate tags.', "Tag <span class='dark:text-warning'>$tag</span> already added.");

                    continue;
                }
                $found = $this->resourceTags()->where('name', $tag)->first();
                if (! $found && ! $canCreateTags) {
                    $this->dispatch('error', 'Insufficient permissions.', "Tag <span class='dark:text-warning'>".e($tag).'</span> does not exist, and you do not have permission to create team tags.');

                    continue;
                }
                $found ??= Tag::create([
                    'name' => $tag,
                    'team_id' => $this->resourceTeamId(),
                ]);
                $this->resource->tags()->attach($found->id);
            }
            $this->refresh();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function addTag(string $id)
    {
        try {
            $this->authorize('update', $this->resource);
            $tag = $this->resourceTags()->findOrFail($id);
            if ($this->resource->tags()->whereKey($tag->id)->exists()) {
                $this->dispatch('error', 'Duplicate tags.', 'Tag <span class=\'dark:text-warning\'>'.e($tag->name).'</span> already added.');

                return;
            }
            $this->resource->tags()->attach($tag->id);
            $this->refresh();
            $this->dispatch('success', 'Tag added.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function deleteTag(string $id)
    {
        try {
            $this->authorize('update', $this->resource);
            // The tag stays, also without resources. Delete it on the Tags page.
            $this->resource->tags()->detach($id);
            $this->refresh();
            $this->dispatch('success', 'Tag removed.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    private function resourceTags(): Builder
    {
        return Tag::query()->where('team_id', $this->resourceTeamId())->orderBy('name');
    }

    /** A cluster stack has a team relation; the other resources return the Team. */
    private function resourceTeamId(): ?int
    {
        $team = $this->resource->team();

        return $team instanceof BelongsTo ? $team->getParentKey() : $team?->id;
    }

    public function refresh()
    {
        $this->resource->refresh(); // Remove this when legacy_model_binding is false
        $this->loadTags();
        $this->reset('newTags');
    }
}

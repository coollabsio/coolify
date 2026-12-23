<?php

namespace App\Actions\Shared;

use App\Models\Tag;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Tags::submit() and its Svelte endpoint (Sections\TagsSection::add()): assigns the tags of
 * a space-separated list to an application, database, or service. A name that is not a team tag yet becomes one
 * when the user may create team tags. The caller authorizes `update` on the resource and validates the list.
 */
class AddResourceTags
{
    use AsAction;

    /**
     * @return list<array{0: 'error', 1: string, 2: string}> The error toasts [type, title, description], in order.
     */
    public function handle(Model $resource, User $user, string $newTags): array
    {
        $errors = [];
        $tags = str($newTags)->trim()->explode(' ');
        $canCreateTags = $user->can('create', [Tag::class, $resource->team()]);
        foreach ($tags as $tag) {
            $tag = strtolower(strip_tags($tag));
            if (strlen($tag) < 2) {
                $errors[] = ['error', 'Invalid tag.', "Tag <span class='dark:text-warning'>$tag</span> is invalid. Min length is 2."];

                continue;
            }
            if ($resource->tags()->where('name', $tag)->exists()) {
                $errors[] = ['error', 'Duplicate tags.', "Tag <span class='dark:text-warning'>$tag</span> already added."];

                continue;
            }
            $found = Tag::query()->where('team_id', $resource->team()?->id)->where('name', $tag)->first();
            if (! $found && ! $canCreateTags) {
                $errors[] = ['error', 'Insufficient permissions.', "Tag <span class='dark:text-warning'>".e($tag).'</span> does not exist, and you do not have permission to create team tags.'];

                continue;
            }
            $found ??= Tag::create([
                'name' => $tag,
                'team_id' => $resource->team()->id,
            ]);
            $resource->tags()->attach($found->id);
        }

        return $errors;
    }
}

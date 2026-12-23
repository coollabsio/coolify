<?php

namespace App\Actions\Tag;

use App\Models\Tag;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and creates a tag of a team. The "New tag" modal of the tags list and the tags canvas
 * (Livewire\Concerns\CreatesTags) and their Svelte versions (Web\Tags\TagController, Web\Canvas\CanvasController)
 * use this action. The caller authorizes the user (`create` on Tag). Errors are keyed `newTagName`, the field of the form.
 */
class CreateTag
{
    use AsAction;

    /**
     * @throws ValidationException
     */
    public function handle(mixed $name, int $teamId): Tag
    {
        Validator::make(
            ['newTagName' => $name],
            ['newTagName' => ['required', 'string', 'min:2', 'max:255', 'regex:/^\S+$/']],
            ['newTagName.regex' => 'A tag name cannot contain spaces.'],
        )->validate();
        $name = strtolower(trim(strip_tags($name)));
        if (mb_strlen($name) < 2) {
            throw ValidationException::withMessages(['newTagName' => 'The tag name must be at least 2 characters after sanitization.']);
        }
        if (Tag::query()->where('team_id', $teamId)->where('name', $name)->exists()) {
            throw ValidationException::withMessages(['newTagName' => 'A tag with this name already exists.']);
        }

        return Tag::create(['name' => $name, 'team_id' => $teamId]);
    }
}

<?php

namespace App\Actions\PrivateKey;

use App\Models\PrivateKey;
use App\Support\ValidationPatterns;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Save changes" of the private key editor: the name, the description, and an optional replacement key. The stored
 * key is never sent to the browser. Livewire\Security\PrivateKey\Show and Web\Security\PrivateKeyController validate
 * with rules(), messages(), and ATTRIBUTES, and authorize `update` first.
 */
class UpdatePrivateKey
{
    use AsAction;

    public const ATTRIBUTES = [
        'name' => 'name',
        'description' => 'description',
        'newPrivateKey' => 'private key',
    ];

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'newPrivateKey' => 'nullable|string',
            'isGitRelated' => 'nullable|boolean',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge(
            ValidationPatterns::combinedMessages(),
            [
                'name.required' => 'The Name field is required.',
                'newPrivateKey.string' => 'The Private Key must be a valid string.',
            ]
        );
    }

    public function handle(PrivateKey $privateKey, string $name, ?string $description, ?string $newPrivateKey, bool $isGitRelated): void
    {
        $privateKey->name = $name;
        $privateKey->description = filled($description) ? $description : null;
        if (filled(trim((string) $newPrivateKey))) {
            $privateKey->private_key = $newPrivateKey;
        }
        $privateKey->is_git_related = $isGitRelated;
        $privateKey->save();
    }
}

<?php

namespace App\Actions\PrivateKey;

use App\Models\PrivateKey;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and saves a private key that the user pasted ("Add Private Key Manually"). The Livewire form
 * (Livewire\Security\PrivateKey\Create) and its Svelte version on the private key page of a server
 * (Web\Server\ServerPrivateKeyController::store()) use the rules and messages of this action. The caller
 * authorizes `create` on PrivateKey and keeps the form on the team that it was opened for.
 */
class CreatePrivateKey
{
    use AsAction;

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'value' => 'required|string',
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
                'value.required' => 'The Private Key field is required.',
                'value.string' => 'The Private Key must be a valid string.',
            ]
        );
    }

    /**
     * The live check of the pasted key: the public key, or the error of the key.
     *
     * @return array{publicKey: string, error: string|null}
     */
    public static function inspect(mixed $value): array
    {
        $value = is_string($value) ? $value : '';
        $error = PrivateKey::validationError($value);

        return ['publicKey' => $error ? '' : (string) PrivateKey::extractPublicKeyFromPrivate($value), 'error' => $error];
    }

    /**
     * @param  array{name?: mixed, description?: mixed, value?: mixed}  $input
     *
     * @throws ValidationException with the field keys `name`, `description`, and `value`
     */
    public function handle(array $input, int $teamId): PrivateKey
    {
        $validated = Validator::make($input, self::rules(), self::messages())->validate();

        return PrivateKey::createAndStore([
            'name' => $validated['name'],
            'description' => $validated['description'] ?? null,
            'private_key' => trim($validated['value'])."\n",
            'team_id' => $teamId,
        ]);
    }
}

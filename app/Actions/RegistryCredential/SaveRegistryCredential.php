<?php

namespace App\Actions\RegistryCredential;

use App\Models\RegistryCredential;
use App\Services\DockerRegistryLogins;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates or updates a registry credential of a team. Livewire\Security\RegistryCredentialForm and its Svelte
 * version (Web\Security\RegistryCredentialController) use it. The caller authorizes.
 */
class SaveRegistryCredential
{
    use AsAction;

    /**
     * @param  array{name: mixed, registry: string, username: mixed, password: mixed}  $input  `registry` as DockerRegistryLogins::normalizeRegistry() returns it
     *
     * @throws ValidationException
     */
    public function handle(int $teamId, ?RegistryCredential $credential, array $input): RegistryCredential
    {
        $validated = Validator::make($input, self::rules($credential === null), self::messages())->validate();
        $attributes = [
            'name' => trim($validated['name']),
            'registry' => $validated['registry'],
            'username' => $validated['username'],
            ...(filled($validated['password'] ?? null) ? ['password' => $validated['password']] : []),
        ];

        if ($credential === null) {
            $credential = RegistryCredential::query()->create(['team_id' => $teamId, ...$attributes]);
        } else {
            $credential->update($attributes);
        }
        auditLog($credential->wasRecentlyCreated ? 'ui.registry_credential.created' : 'ui.registry_credential.updated', [
            'team_id' => $credential->team_id,
            'registry_credential_uuid' => $credential->uuid,
            'registry' => $credential->registry,
        ]);

        return $credential;
    }

    /**
     * @return array<string, array<int, string>>
     */
    private static function rules(bool $creating): array
    {
        return [
            'name' => ['required', 'string', 'max:255'],
            'registry' => ['required', 'string', 'max:255', 'regex:'.DockerRegistryLogins::REGISTRY_PATTERN],
            'username' => ['required', 'string', 'max:255', 'not_regex:/[:\x00-\x1F\x7F]/'],
            'password' => [$creating ? 'required' : 'nullable', 'string', 'max:8192', 'not_regex:/[\x00-\x1F\x7F]/'],
        ];
    }

    /**
     * @return array<string, string>
     */
    private static function messages(): array
    {
        return [
            'registry.regex' => 'Enter a registry host, for example ghcr.io or registry.example.com:5000.',
            'username.not_regex' => 'The username cannot contain a colon or control characters.',
            'password.not_regex' => 'The password cannot contain control characters.',
        ];
    }
}

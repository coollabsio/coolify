<?php

namespace App\Actions\CloudProviderToken;

use App\Models\CloudProviderToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the name and the description of a cloud provider token and writes the audit log entry.
 * Livewire\Security\CloudProviderToken\Show and Web\Security\CloudTokenController validate with rules() and
 * messages() and authorize `update` first.
 */
class UpdateCloudProviderToken
{
    use AsAction;

    /**
     * @return array<string, string>
     */
    public static function rules(): array
    {
        return [
            'name' => 'required|string|max:255',
            'description' => 'nullable|string|max:1000',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'name.required' => 'Token name is required.',
        ];
    }

    public function handle(CloudProviderToken $cloudProviderToken, string $name, ?string $description): void
    {
        $description = trim($description ?? '');

        $cloudProviderToken->update([
            'name' => $name,
            'description' => $description === '' ? null : $description,
        ]);

        auditLog('ui.cloud_token.updated', [
            'team_id' => $cloudProviderToken->team_id,
            'cloud_token_uuid' => $cloudProviderToken->uuid,
            'cloud_token_name' => $cloudProviderToken->name,
            'provider' => $cloudProviderToken->provider,
        ]);
    }
}

<?php

namespace App\Actions\CloudProviderToken;

use App\Models\CloudProviderToken;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates a cloud provider API token with its provider and saves it. Livewire\Security\CloudProviderTokenForm
 * and the Svelte Cloud token page (Web\Server\ServerCloudProviderTokenController) use this action. The caller
 * authorizes the user (`create` on CloudProviderToken) and makes sure that the team is the team that the form
 * was opened for.
 */
class CreateCloudProviderToken
{
    use AsAction;

    /**
     * @return array<string, string>
     */
    public static function rules(): array
    {
        return [
            'provider' => 'required|string|in:hetzner,digitalocean,vultr,hostinger',
            'token' => 'required|string',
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
            'provider.required' => 'Please select a cloud provider.',
            'provider.in' => 'Invalid cloud provider selected.',
            'token.required' => 'API token is required.',
            'name.required' => 'Token name is required.',
        ];
    }

    /**
     * @param  array{provider?: mixed, token?: mixed, name?: mixed, description?: mixed}  $input
     * @return CloudProviderToken|null the saved token, or null when the provider rejects the token
     *
     * @throws ValidationException
     */
    public function handle(array $input, int $teamId): ?CloudProviderToken
    {
        $input = Validator::make($input, self::rules(), self::messages())->validate();

        if (! self::tokenWorks($input['provider'], $input['token'])) {
            return null;
        }

        $description = trim($input['description'] ?? '');

        $savedToken = CloudProviderToken::create([
            'team_id' => $teamId,
            'provider' => $input['provider'],
            'token' => $input['token'],
            'name' => $input['name'],
            'description' => $description === '' ? null : $description,
        ]);

        auditLog('ui.cloud_token.created', [
            'team_id' => $teamId,
            'cloud_token_uuid' => $savedToken->uuid,
            'cloud_token_name' => $savedToken->name,
            'provider' => $savedToken->provider,
        ]);

        return $savedToken;
    }

    private static function tokenWorks(string $provider, string $token): bool
    {
        try {
            if ($provider === 'hetzner') {
                $response = Http::withHeaders([
                    'Authorization' => 'Bearer '.$token,
                ])->timeout(10)->get('https://api.hetzner.cloud/v1/servers');

                return $response->successful();
            }

            if ($provider === 'digitalocean') {
                $response = Http::withToken($token)
                    ->acceptJson()
                    ->timeout(10)
                    ->get('https://api.digitalocean.com/v2/account');

                return $response->successful();
            }

            if ($provider === 'vultr') {
                $response = Http::withHeaders([
                    'Authorization' => 'Bearer '.$token,
                ])->timeout(10)->get('https://api.vultr.com/v2/account');

                return $response->successful();
            }

            if ($provider === 'hostinger') {
                $response = Http::withToken($token)
                    ->acceptJson()
                    ->timeout(10)
                    ->get('https://developers.hostinger.com/api/vps/v1/virtual-machines');

                return $response->successful();
            }

            return false;
        } catch (\Throwable $e) {
            return false;
        }
    }
}

<?php

namespace App\Livewire\Security;

use App\Actions\IntegrationToken\CreateIntegrationToken;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\IntegrationToken;
use App\Services\IntegrationTokenValidator;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class IntegrationTokenForm extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    public bool $modal_mode = false;

    public string $provider = 'cloudflare';

    public string $name = '';

    public string $token = '';

    public array $capabilities = ['dns'];

    public bool $restrictToEnvironments = false;

    public array $environmentUuids = [];

    public array $metadata = [];

    public bool $automaticDns = true;

    public bool $proxiedDns = false;

    public function mount(): void
    {
        $this->authorize('create', IntegrationToken::class);
    }

    public function updatedProvider(): void
    {
        $this->reset(['restrictToEnvironments', 'environmentUuids']);
        if (in_array($this->provider, IntegrationToken::DNS_PROVIDERS, true)) {
            $this->capabilities = ['dns'];
            $this->metadata = [];
            $this->automaticDns = true;
            $this->proxiedDns = false;
        } else {
            $this->capabilities = ['secrets'];
            $this->metadata = $this->provider === 'infisical'
                ? ['base_url' => 'https://app.infisical.com']
                : [];
        }
    }

    /**
     * Cloudflare Tunnel setup also writes DNS records, so selecting `tunnel` also selects `dns`.
     */
    public function updatedCapabilities(): void
    {
        if (in_array('tunnel', $this->capabilities, true) && ! in_array('dns', $this->capabilities, true)) {
            $this->capabilities[] = 'dns';
        }
    }

    protected function rules(): array
    {
        return CreateIntegrationToken::rules($this->provider) + [
            'automaticDns' => ['boolean'],
            'proxiedDns' => ['boolean'],
        ];
    }

    protected function messages(): array
    {
        return [
            'capabilities.required' => 'Select at least one capability.',
            'capabilities.min' => 'Select at least one capability.',
            'token.regex' => 'Use a Doppler service token (dp.st.*) or service account token (dp.sa.*).',
        ];
    }

    public function addToken(IntegrationTokenValidator $validator): void
    {
        $this->authorize('create', IntegrationToken::class);

        $this->validate(['environmentUuids' => ['array', 'list'], 'environmentUuids.*' => ['string', 'distinct']]);
        $validated = $this->validate();

        try {
            $teamId = $this->mountedTeamId();
            $integrationToken = CreateIntegrationToken::run(
                $teamId,
                $validated['provider'],
                $validated['name'],
                $validated['token'],
                $validated['capabilities'],
                data_get($validated, 'metadata', []),
                $validated['automaticDns'],
                $validated['proxiedDns'],
                in_array($this->provider, IntegrationToken::SECRET_MANAGER_PROVIDERS, true) ? ['environment_uuids' => $this->restrictToEnvironments ? $this->environmentUuids : null] : [],
            );

            auditLog('ui.integration_token.created', [
                'team_id' => $teamId,
                'integration_token_uuid' => $integrationToken->uuid,
                'integration_token_name' => $integrationToken->name,
                'provider' => $integrationToken->provider,
            ]);

            $this->reset(['name', 'token', 'restrictToEnvironments', 'environmentUuids']);
            $this->dispatch('integrationTokenAdded');

            if ($this->modal_mode) {
                $this->dispatch('close-modal');
            }

            $this->dispatch('success', 'Integration token added successfully.');
        } catch (ValidationException $e) {
            $this->addError('environmentUuids', $e->getMessage());
        } catch (ConnectionException) {
            $this->dispatch('error', $validator->connectionErrorMessage($validated['provider']));
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.security.integration-token-form');
    }
}

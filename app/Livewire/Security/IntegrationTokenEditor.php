<?php

namespace App\Livewire\Security;

use App\Actions\IntegrationToken\DeleteIntegrationToken;
use App\Actions\IntegrationToken\UpdateIntegrationToken;
use App\Models\IntegrationToken;
use App\Services\Dns\DnsRecordManager;
use App\Services\IntegrationTokenValidator;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;

class IntegrationTokenEditor extends Component
{
    use AuthorizesRequests;

    public IntegrationToken $integrationToken;

    public string $name = '';

    public string $newToken = '';

    public array $capabilities = [];

    public bool $restrictToEnvironments = false;

    public array $environmentUuids = [];

    /** @var list<string>|null The environment access that the form shows as saved. Null means all team environments. */
    #[Locked]
    public ?array $savedEnvironmentAccess = null;

    public array $metadata = [];

    public int $zoneCount = 0;

    /** @var array<int, array{id: int, name: string, account_name: ?string, managed_records_count: int}> */
    public array $zones = [];

    public bool $automaticDns = true;

    public bool $proxiedDns = false;

    public function mount(string $integration_token_uuid): void
    {
        $this->integrationToken = IntegrationToken::ownedByCurrentTeam()
            ->whereUuid($integration_token_uuid)
            ->firstOrFail();

        $this->authorize('view', $this->integrationToken);

        $this->name = $this->integrationToken->name;
        $this->capabilities = $this->integrationToken->capabilities;
        $this->loadEnvironmentAccess();
        $this->metadata = $this->integrationToken->metadata ?? [];
        $this->loadZones();
        $this->automaticDns = $this->integrationToken->automaticDnsEnabled();
        $this->proxiedDns = $this->integrationToken->proxiedDnsEnabled();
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
        $rules = UpdateIntegrationToken::rules($this->integrationToken->provider);
        $rules['newToken'] = $rules['token'];
        unset($rules['name'], $rules['token']);

        return ['name' => ['required', 'string', 'max:255']] + $rules + [
            'automaticDns' => ['boolean'],
            'proxiedDns' => ['boolean'],
        ];
    }

    protected function messages(): array
    {
        return UpdateIntegrationToken::messages();
    }

    public function save(IntegrationTokenValidator $validator): void
    {
        $this->authorize('update', $this->integrationToken);
        $this->validate(['environmentUuids' => ['array', 'list'], 'environmentUuids.*' => ['string', 'distinct']]);
        $validated = $this->validate();
        $access = $this->changedEnvironmentAccess();

        try {
            UpdateIntegrationToken::run(
                $this->integrationToken,
                $validated['name'],
                $validated['newToken'],
                $validated['capabilities'],
                data_get($validated, 'metadata', []),
                $validated['automaticDns'],
                $validated['proxiedDns'],
                'ui',
                $access,
            );
        } catch (ValidationException $e) {
            if (isset($e->errors()['environment_uuids'])) {
                $this->addError('environmentUuids', $e->errors()['environment_uuids'][0]);

                return;
            }
            $this->addError('newToken', $e->validator->errors()->first('token'));

            return;
        } catch (ConnectionException) {
            $this->dispatch('error', $validator->connectionErrorMessage($this->integrationToken->provider));

            return;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return;
        }

        $this->newToken = '';
        $this->loadEnvironmentAccess();
        $this->loadZones();
        $this->dispatch(
            'integration-token-updated',
            uuid: $this->integrationToken->uuid,
            name: $this->integrationToken->name,
            restricted: $this->integrationToken->restrict_to_environments,
            capabilities: $this->integrationToken->capabilities,
        );
        $this->dispatch('success', 'Integration token updated successfully.');
    }

    public function delete(string $password = ''): void
    {
        $this->authorize('delete', $this->integrationToken);

        if ($blocker = DeleteIntegrationToken::run($this->integrationToken, $this->integrationToken->team_id)) {
            $this->dispatch('error', $blocker);

            return;
        }

        $this->dispatch('integration-token-deleted', uuid: $this->integrationToken->uuid);
        $this->dispatch('close-modal');
        $this->dispatch('success', 'Integration token deleted successfully.');
    }

    public function refreshZones(DnsRecordManager $dnsRecords): void
    {
        $this->authorize('update', $this->integrationToken);
        try {
            $dnsRecords->syncZones($this->integrationToken);
            $this->integrationToken->refresh();
            $this->loadZones();
            $this->dispatch('success', "{$this->integrationToken->providerName()} zones refreshed. {$this->zoneCount} accessible zones found.");
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        $this->authorize('view', $this->integrationToken);

        return view('livewire.security.integration-token-editor', [
            'affectedResources' => $this->restrictToEnvironments ? $this->affectedResources() : [],
        ]);
    }

    private function loadEnvironmentAccess(): void
    {
        $this->savedEnvironmentAccess = $this->integrationToken->environmentAccess();
        $this->restrictToEnvironments = $this->savedEnvironmentAccess !== null;
        $this->environmentUuids = $this->savedEnvironmentAccess ?? [];
    }

    /**
     * @return array{environment_uuids?: list<string>|null}
     */
    private function changedEnvironmentAccess(): array
    {
        try {
            return $this->integrationToken->changedEnvironmentAccess(
                $this->savedEnvironmentAccess,
                $this->restrictToEnvironments ? $this->environmentUuids : null,
            );
        } catch (ValidationException $e) {
            $this->loadEnvironmentAccess();

            throw ValidationException::withMessages(['environmentUuids' => $e->errors()['environment_uuids']]);
        }
    }

    /**
     * @return list<string>
     */
    private function affectedResources(): array
    {
        return collect($this->integrationToken->resourcesWithAccess())
            ->reject(fn (array $resource): bool => in_array($resource['environmentUuid'], $this->environmentUuids, true))
            ->pluck('label')->values()->all();
    }

    private function loadZones(): void
    {
        $this->zones = $this->integrationToken->dnsZones()
            ->select(['id', 'integration_token_id', 'name', 'account_name'])
            ->withCount('managedRecords')
            ->orderBy('name')
            ->get()
            ->map(fn ($zone) => [
                'id' => $zone->id,
                'name' => $zone->name,
                'account_name' => $zone->account_name,
                'managed_records_count' => $zone->managed_records_count,
            ])
            ->all();
        $this->zoneCount = count($this->zones);
    }
}

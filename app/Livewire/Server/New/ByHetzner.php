<?php

namespace App\Livewire\Server\New;

use App\Actions\Server\NewServer\ProvisionHetznerServer;
use App\Livewire\Server\New\Concerns\AuthorizesCloudProviderAccess;
use App\Livewire\Server\New\Concerns\SetsImageScanning;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Http;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ByHetzner extends Component
{
    use AuthorizesCloudProviderAccess;
    use AuthorizesRequests;
    use SetsImageScanning;

    // Step tracking
    public int $current_step = 1;

    // Locked data
    #[Locked]
    public Collection $available_tokens;

    #[Locked]
    public $private_keys;

    #[Locked]
    public $limit_reached;

    // Step 1: Token selection
    public ?int $selected_token_id = null;

    public ?string $selectedTokenUuid = null;

    // Step 2: Server configuration
    public array $locations = [];

    public array $images = [];

    public array $serverTypes = [];

    public array $hetznerSshKeys = [];

    public array $hetznerFirewalls = [];

    public array $hetznerNetworks = [];

    public ?string $selected_location = null;

    public ?int $selected_image = null;

    public ?string $selected_server_type = null;

    public array $selectedHetznerSshKeyIds = [];

    public array $selectedHetznerFirewallIds = [];

    public array $selectedHetznerNetworkIds = [];

    public string $server_name = '';

    public ?int $private_key_id = null;

    public bool $loading_data = false;

    public ?string $provider_data_error = null;

    public bool $enable_ipv4 = true;

    public bool $enable_ipv6 = true;

    public bool $enable_backups = false;

    public bool $show_cloud_init_script = false;

    public ?string $cloud_init_script = null;

    public bool $save_cloud_init_script = false;

    public ?string $cloud_init_script_name = null;

    public ?int $selected_cloud_init_script_id = null;

    #[Locked]
    public Collection $saved_cloud_init_scripts;

    public bool $from_onboarding = false;

    public function mount(?string $selectedTokenUuid = null)
    {
        try {
            $this->authorize('viewAny', CloudProviderToken::class);
            $this->loadTokens();
            $this->selectTokenFromUrl($selectedTokenUuid);
            $this->loadSavedCloudInitScripts();
            $this->server_name = generate_random_name();
            $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();

            if ($this->private_keys->count() > 0) {
                $this->private_key_id = $this->private_keys->first()->id;
            }

            if ($this->selectedTokenUuid) {
                $this->current_step = 2;
                $this->loading_data = true;
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function loadSavedCloudInitScripts()
    {
        $this->saved_cloud_init_scripts = CloudInitScript::ownedByCurrentTeam()->get();
    }

    public function getListeners()
    {
        return [
            'tokenAdded.hetzner' => 'handleTokenAdded',
            'privateKeyCreated' => 'handlePrivateKeyCreated',
            'modalClosed' => 'resetSelection',
        ];
    }

    public function resetSelection()
    {
        $this->selected_token_id = null;
        $this->current_step = 1;
        $this->enable_backups = false;
        $this->cloud_init_script = null;
        $this->save_cloud_init_script = false;
        $this->cloud_init_script_name = null;
        $this->selected_cloud_init_script_id = null;
        $this->show_cloud_init_script = false;
        $this->selectedHetznerSshKeyIds = [];
        $this->selectedHetznerFirewallIds = [];
        $this->selectedHetznerNetworkIds = [];
    }

    public function loadTokens()
    {
        $this->available_tokens = CloudProviderToken::ownedByCurrentTeam()
            ->where('provider', 'hetzner')
            ->get();
    }

    public function handleTokenAdded($tokenId)
    {
        // Refresh token list
        $this->loadTokens();

        // Auto-select the new token
        $this->selected_token_id = $tokenId;

        // Automatically proceed to next step
        $this->nextStep();
    }

    public function handlePrivateKeyCreated($keyId)
    {
        // Refresh private keys list
        $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();

        // Auto-select the new key
        $this->private_key_id = $keyId;

        // Clear validation errors for private_key_id
        $this->resetErrorBag('private_key_id');
    }

    protected function rules(): array
    {
        $rules = [
            'selected_token_id' => ['required', 'integer', Rule::exists('cloud_provider_tokens', 'id')->where('team_id', currentTeam()->id)],
        ];

        if ($this->current_step === 2) {
            $rules = array_merge($rules, ProvisionHetznerServer::rules(currentTeam()->id));
        }

        return $rules;
    }

    protected function messages(): array
    {
        return [
            'selected_token_id.required' => 'Please select a Hetzner token.',
            'selected_token_id.exists' => 'Selected token not found.',
        ];
    }

    public function selectToken(int $tokenId): mixed
    {
        $this->selected_token_id = $tokenId;

        return $this->nextStep();
    }

    private function selectTokenFromUrl(?string $selectedTokenUuid): void
    {
        if (! $selectedTokenUuid) {
            return;
        }

        $token = $this->available_tokens->firstWhere('uuid', $selectedTokenUuid);

        if (! $token) {
            return;
        }

        $this->selectedTokenUuid = $selectedTokenUuid;
        $this->selected_token_id = $token->id;
    }

    private function validateHetznerToken(string $token): bool
    {
        try {
            $response = Http::withHeaders([
                'Authorization' => 'Bearer '.$token,
            ])->timeout(10)->get('https://api.hetzner.cloud/v1/servers');

            return $response->successful();
        } catch (\Throwable $e) {
            return false;
        }
    }

    private function getHetznerToken(): string
    {
        if ($this->selected_token_id) {
            $token = $this->available_tokens->firstWhere('id', $this->selected_token_id);

            return $token ? $token->token : '';
        }

        return '';
    }

    public function nextStep()
    {
        // Validate step 1 - just need a token selected
        $this->validate([
            'selected_token_id' => ['required', 'integer', Rule::exists('cloud_provider_tokens', 'id')->where('team_id', currentTeam()->id)],
        ]);

        try {
            if (! $this->selectedTokenUuid) {
                $token = $this->available_tokens->firstWhere('id', $this->selected_token_id);

                if ($token) {
                    return $this->redirectRoute('server.create.token', [
                        'type' => 'hetzner',
                        'token_uuid' => $token->uuid,
                    ], navigate: true);
                }
            }

            // Move to step 2; provider data is loaded after initial render via wire:init.
            $this->current_step = 2;
            $this->loading_data = true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function previousStep()
    {
        if ($this->selectedTokenUuid) {
            return $this->redirectRoute('server.create.type', ['type' => 'hetzner'], navigate: true);
        }

        $this->current_step = 1;
    }

    public function loadHetznerData(): void
    {
        $token = $this->getHetznerToken();

        if (! $token) {
            $this->loading_data = false;
            $this->dispatch('error', 'Please select a valid Hetzner token.');

            return;
        }

        $this->loading_data = true;
        $this->provider_data_error = null;
        $this->selectedHetznerSshKeyIds = [];
        $this->selectedHetznerFirewallIds = [];
        $this->selectedHetznerNetworkIds = [];

        try {
            $providerData = ProvisionHetznerServer::providerData($token);
            $this->locations = $providerData['locations'];
            $this->serverTypes = $providerData['serverTypes'];
            $this->images = $providerData['images'];
            $this->hetznerSshKeys = $providerData['sshKeys'];
            $this->hetznerFirewalls = $providerData['firewalls'];
            $this->hetznerNetworks = $providerData['networks'];
            $this->loading_data = false;
        } catch (\Throwable $e) {
            $this->loading_data = false;
            $this->provider_data_error = ProvisionHetznerServer::providerDataError($e);
            $this->dispatch('error', $this->provider_data_error);
        }
    }

    private function getCpuVendorInfo(array $serverType): ?string
    {
        $name = strtolower($serverType['name'] ?? '');

        if (str_starts_with($name, 'ccx')) {
            return 'AMD Milan EPYC™';
        } elseif (str_starts_with($name, 'cpx')) {
            return 'AMD EPYC™';
        } elseif (str_starts_with($name, 'cx')) {
            return 'Intel®/AMD';
        } elseif (str_starts_with($name, 'cax')) {
            return 'Ampere®';
        }

        return null;
    }

    public function getAvailableServerTypesProperty()
    {
        if (! $this->selected_location) {
            return [];
        }

        $filtered = collect($this->serverTypes)
            ->filter(function ($type) {
                if (! isset($type['locations'])) {
                    return false;
                }

                $locationNames = collect($type['locations'])->pluck('name')->toArray();

                return in_array($this->selected_location, $locationNames);
            })
            ->map(function ($serverType) {
                $serverType['cpu_vendor_info'] = $this->getCpuVendorInfo($serverType);
                $serverType['out_of_stock'] = $this->isServerTypeOutOfStock($serverType);

                return $serverType;
            })
            ->sortBy('out_of_stock')
            ->values()
            ->toArray();

        return $filtered;
    }

    private function isServerTypeOutOfStock(array $serverType): bool
    {
        return ProvisionHetznerServer::isServerTypeOutOfStock($serverType, $this->selected_location);
    }

    public function getAvailableImagesProperty()
    {

        if (! $this->selected_server_type) {
            return $this->images;
        }

        $serverType = collect($this->serverTypes)->firstWhere('name', $this->selected_server_type);

        if (! $serverType || ! isset($serverType['architecture'])) {

            return $this->images;
        }

        $architecture = $serverType['architecture'];

        $filtered = collect($this->images)
            ->filter(fn ($image) => ($image['architecture'] ?? null) === $architecture)
            ->values()
            ->toArray();

        return $filtered;
    }

    public function getAvailableNetworksProperty(): array
    {
        $attachableNetworks = collect($this->hetznerNetworks)
            ->filter(function (array $network) {
                return collect($network['subnets'] ?? [])->contains(function (array $subnet) {
                    return in_array($subnet['type'] ?? null, ['cloud', 'server'], true);
                });
            });

        if (! $this->selected_location) {
            return $attachableNetworks->values()->toArray();
        }

        $location = collect($this->locations)->firstWhere('name', $this->selected_location);
        $networkZone = $location['network_zone'] ?? null;

        if (! $networkZone) {
            return $attachableNetworks->values()->toArray();
        }

        return $attachableNetworks
            ->filter(function (array $network) use ($networkZone) {
                return collect($network['subnets'] ?? [])->contains(function (array $subnet) use ($networkZone) {
                    return in_array($subnet['type'] ?? null, ['cloud', 'server'], true)
                        && ($subnet['network_zone'] ?? null) === $networkZone;
                });
            })
            ->values()
            ->toArray();
    }

    public function getSelectedServerPriceProperty(): ?string
    {
        if (! $this->selected_server_type) {
            return null;
        }

        $serverType = collect($this->serverTypes)->firstWhere('name', $this->selected_server_type);

        if (! $serverType || ! isset($serverType['prices'][0]['price_monthly']['gross'])) {
            return null;
        }

        $price = $serverType['prices'][0]['price_monthly']['gross'];

        return '€'.number_format($price, 2);
    }

    public function getSelectedServerBackupSurchargeProperty(): ?string
    {
        if (! $this->selected_server_type) {
            return null;
        }

        $serverType = collect($this->serverTypes)->firstWhere('name', $this->selected_server_type);

        if (! $serverType || ! isset($serverType['prices'][0]['price_monthly']['gross'])) {
            return null;
        }

        $price = (float) $serverType['prices'][0]['price_monthly']['gross'];

        return '€'.number_format($price * 0.2, 2);
    }

    public function getAdvancedHetznerOptionsSummaryProperty(): array
    {
        $summary = [];

        if (count($this->selectedHetznerSshKeyIds) > 0) {
            $summary[] = count($this->selectedHetznerSshKeyIds).' extra SSH '.str('key')->plural(count($this->selectedHetznerSshKeyIds));
        }

        if (count($this->selectedHetznerFirewallIds) > 0) {
            $summary[] = count($this->selectedHetznerFirewallIds).' '.str('firewall')->plural(count($this->selectedHetznerFirewallIds));
        }

        if (count($this->selectedHetznerNetworkIds) > 0) {
            $summary[] = count($this->selectedHetznerNetworkIds).' private '.str('network')->plural(count($this->selectedHetznerNetworkIds));
        }

        if ($this->enable_backups) {
            $summary[] = 'Backups on';
        }

        if (! $this->enable_ipv4 || ! $this->enable_ipv6) {
            $summary[] = collect([
                $this->enable_ipv4 ? 'IPv4' : null,
                $this->enable_ipv6 ? 'IPv6' : null,
            ])->filter()->join(' + ') ?: 'No public IP';
        }

        if ($this->show_cloud_init_script || filled($this->cloud_init_script) || filled($this->selected_cloud_init_script_id)) {
            $summary[] = 'Cloud-init';
        }

        return $summary;
    }

    public function showCloudInitScript(): void
    {
        $this->show_cloud_init_script = true;
    }

    public function updatedSelectedLocation($value)
    {
        // Reset server type and image when location changes
        $this->selected_server_type = null;
        $this->selected_image = null;

        $this->selectedHetznerNetworkIds = array_values(array_filter(
            $this->selectedHetznerNetworkIds,
            function (int $selectedNetworkId): bool {
                return collect($this->availableNetworks)->contains('id', $selectedNetworkId);
            }
        ));
    }

    public function updatedSelectedServerType($value)
    {
        // Reset image when server type changes
        $this->selected_image = null;
    }

    public function updatedSelectedImage($value)
    {
        //
    }

    public function updatedSelectedCloudInitScriptId($value)
    {
        if ($value) {
            $script = CloudInitScript::ownedByCurrentTeam()->findOrFail($value);
            $this->cloud_init_script = $script->script;
            $this->cloud_init_script_name = $script->name;
            $this->show_cloud_init_script = true;
        }
    }

    public function updatedSaveCloudInitScript(bool $value): void
    {
        if (! $value) {
            $this->cloud_init_script_name = null;
        }
    }

    public function clearCloudInitScript()
    {
        $this->selected_cloud_init_script_id = null;
        $this->cloud_init_script = '';
        $this->cloud_init_script_name = '';
        $this->save_cloud_init_script = false;
        $this->show_cloud_init_script = false;
    }

    public function submit()
    {
        $this->validate();

        $selectedServerType = collect($this->serverTypes)->firstWhere('name', $this->selected_server_type);
        if ($selectedServerType && $this->isServerTypeOutOfStock($selectedServerType)) {
            $this->addError('selected_server_type', 'This server type is out of stock in the selected location. Select a different server type or location.');

            return null;
        }

        if (! $this->enable_ipv4 && ! $this->enable_ipv6) {
            $this->addError('enable_ipv4', 'Enable at least one public IP protocol.');
            $this->addError('enable_ipv6', 'Enable at least one public IP protocol.');

            return null;
        }

        try {
            $this->authorize('create', Server::class);

            if (Team::serverLimitReached()) {
                return $this->dispatch('error', 'You have reached the server limit for your subscription.');
            }

            $input = [
                'server_name' => $this->server_name,
                'selected_location' => $this->selected_location,
                'selected_image' => $this->selected_image,
                'selected_server_type' => $this->selected_server_type,
                'private_key_id' => $this->private_key_id,
                'selectedHetznerSshKeyIds' => $this->selectedHetznerSshKeyIds,
                'selectedHetznerFirewallIds' => $this->selectedHetznerFirewallIds,
                'selectedHetznerNetworkIds' => $this->selectedHetznerNetworkIds,
                'enable_ipv4' => $this->enable_ipv4,
                'enable_ipv6' => $this->enable_ipv6,
                'enable_backups' => $this->enable_backups,
                'cloud_init_script' => $this->cloud_init_script,
                'save_cloud_init_script' => $this->save_cloud_init_script,
                'cloud_init_script_name' => $this->cloud_init_script_name,
            ];
            if (ProvisionHetznerServer::savesCloudInitScript($input)) {
                $this->authorize('create', CloudInitScript::class);
            }

            $server = ProvisionHetznerServer::run(
                $input,
                $this->selected_token_id,
                $this->getHetznerToken(),
                currentTeam()->id,
                $this->scan_images === 'on',
            );

            if ($this->from_onboarding) {
                // Complete the boarding when server is successfully created via Hetzner
                currentTeam()->update([
                    'show_boarding' => false,
                ]);
                refreshSession();

                return redirectRoute($this, 'server.show', [$server->uuid]);
            }

            return redirectRoute($this, 'server.show', [$server->uuid]);
        } catch (ValidationException $e) {
            if (! isset($e->errors()['server'])) {
                throw $e;
            }

            return $this->dispatch('error', 'You have reached the server limit for your subscription.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.new.by-hetzner');
    }
}

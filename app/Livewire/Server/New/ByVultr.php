<?php

namespace App\Livewire\Server\New;

use App\Actions\Server\NewServer\ProvisionVultrServer;
use App\Livewire\Server\New\Concerns\AuthorizesCloudProviderAccess;
use App\Livewire\Server\New\Concerns\SetsImageScanning;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Validation\Rule;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ByVultr extends Component
{
    use AuthorizesCloudProviderAccess;
    use AuthorizesRequests;
    use SetsImageScanning;

    public int $current_step = 1;

    #[Locked]
    public Collection $available_tokens;

    #[Locked]
    public $private_keys;

    #[Locked]
    public $limit_reached;

    public ?int $selected_token_id = null;

    public ?string $selectedTokenUuid = null;

    public array $regions = [];

    public array $plans = [];

    public array $operatingSystems = [];

    public array $vultrSshKeys = [];

    public ?string $selected_region = null;

    public ?string $selected_plan = null;

    public ?int $selected_os_id = null;

    public array $selectedVultrSshKeyIds = [];

    public string $server_name = '';

    public ?int $private_key_id = null;

    public bool $loading_data = false;

    public ?string $provider_data_error = null;

    public bool $enable_ipv6 = true;

    public bool $disable_public_ipv4 = false;

    public ?string $cloud_init_script = null;

    public bool $save_cloud_init_script = false;

    public ?string $cloud_init_script_name = null;

    public ?int $selected_cloud_init_script_id = null;

    #[Locked]
    public Collection $saved_cloud_init_scripts;

    public bool $from_onboarding = false;

    public function mount(?string $selectedTokenUuid = null): void
    {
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
    }

    public function getListeners(): array
    {
        return [
            'tokenAdded' => 'handleTokenAdded',
            'privateKeyCreated' => 'handlePrivateKeyCreated',
            'modalClosed' => 'resetSelection',
        ];
    }

    public function loadTokens(): void
    {
        $this->available_tokens = CloudProviderToken::ownedByCurrentTeam()
            ->where('provider', 'vultr')
            ->get();
    }

    public function loadSavedCloudInitScripts(): void
    {
        $this->saved_cloud_init_scripts = CloudInitScript::ownedByCurrentTeam()->get();
    }

    public function resetSelection(): void
    {
        $this->selected_token_id = null;
        $this->current_step = 1;
        $this->cloud_init_script = null;
        $this->save_cloud_init_script = false;
        $this->cloud_init_script_name = null;
        $this->selected_cloud_init_script_id = null;
    }

    public function handleTokenAdded($tokenId): void
    {
        $this->loadTokens();
        $this->selected_token_id = $tokenId;
        $this->nextStep();
    }

    public function handlePrivateKeyCreated($keyId): void
    {
        $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();
        $this->private_key_id = $keyId;
        $this->resetErrorBag('private_key_id');
    }

    protected function rules(): array
    {
        $rules = [
            'selected_token_id' => ['required', 'integer', Rule::exists('cloud_provider_tokens', 'id')->where('team_id', currentTeam()->id)],
        ];

        if ($this->current_step === 2) {
            $rules = array_merge($rules, ProvisionVultrServer::rules(currentTeam()->id));
        }

        return $rules;
    }

    protected function messages(): array
    {
        return [
            'selected_token_id.required' => 'Please select a Vultr token.',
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

    public function nextStep(): mixed
    {
        $this->validate([
            'selected_token_id' => ['required', 'integer', Rule::exists('cloud_provider_tokens', 'id')->where('team_id', currentTeam()->id)],
        ]);

        try {
            if (! $this->selectedTokenUuid) {
                $token = $this->available_tokens->firstWhere('id', $this->selected_token_id);

                if ($token) {
                    return $this->redirectRoute('server.create.token', [
                        'type' => 'vultr',
                        'token_uuid' => $token->uuid,
                    ], navigate: true);
                }
            }

            $this->current_step = 2;
            $this->loading_data = true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        return null;
    }

    public function previousStep(): mixed
    {
        if ($this->selectedTokenUuid) {
            return $this->redirectRoute('server.create.type', ['type' => 'vultr'], navigate: true);
        }

        $this->current_step = 1;

        return null;
    }

    public function updatedSelectedRegion(): void
    {
        $this->selected_plan = null;
    }

    public function updatedSelectedCloudInitScriptId($value): void
    {
        if ($value) {
            $script = CloudInitScript::ownedByCurrentTeam()->findOrFail($value);
            $this->cloud_init_script = $script->script;
            $this->cloud_init_script_name = $script->name;
        }
    }

    public function clearCloudInitScript(): void
    {
        $this->selected_cloud_init_script_id = null;
        $this->cloud_init_script = '';
        $this->cloud_init_script_name = '';
        $this->save_cloud_init_script = false;
    }

    public function getAvailablePlansProperty(): array
    {
        if (! $this->selected_region) {
            return $this->plans;
        }

        return collect($this->plans)
            ->filter(function ($plan) {
                $locations = $plan['locations'] ?? [];

                return empty($locations) || in_array($this->selected_region, $locations);
            })
            ->values()
            ->toArray();
    }

    public function getSelectedServerPriceProperty(): ?string
    {
        if (! $this->selected_plan) {
            return null;
        }

        $plan = collect($this->plans)->firstWhere('id', $this->selected_plan);
        $monthlyCost = $plan['monthly_cost'] ?? null;

        if ($monthlyCost === null) {
            return null;
        }

        return '$'.number_format((float) $monthlyCost, 2);
    }

    public function getAdvancedVultrOptionsSummaryProperty(): array
    {
        $summary = [];

        if (count($this->selectedVultrSshKeyIds) > 0) {
            $summary[] = count($this->selectedVultrSshKeyIds).' extra SSH '.str('key')->plural(count($this->selectedVultrSshKeyIds));
        }

        if (! $this->enable_ipv6) {
            $summary[] = 'IPv6 disabled';
        }

        if ($this->disable_public_ipv4) {
            $summary[] = 'Public IPv4 disabled';
        }

        if (! empty($this->cloud_init_script)) {
            $summary[] = 'cloud-init';
        }

        return $summary;
    }

    private function getVultrToken(): string
    {
        if ($this->selected_token_id) {
            $token = $this->available_tokens->firstWhere('id', $this->selected_token_id);

            return $token ? $token->token : '';
        }

        return '';
    }

    public function loadVultrData(): void
    {
        $token = $this->getVultrToken();

        if (! $token) {
            $this->loading_data = false;
            $this->dispatch('error', 'Please select a valid Vultr token.');

            return;
        }

        $this->loading_data = true;
        $this->provider_data_error = null;

        try {
            $providerData = ProvisionVultrServer::providerData($token);
            $this->regions = $providerData['regions'];
            $this->plans = $providerData['plans'];
            $this->operatingSystems = $providerData['operatingSystems'];
            $this->vultrSshKeys = $providerData['sshKeys'];
            $this->loading_data = false;
        } catch (\Throwable $e) {
            $this->loading_data = false;
            $this->provider_data_error = ProvisionVultrServer::providerDataError($e);
            $this->dispatch('error', $this->provider_data_error);
        }
    }

    public function submit(): mixed
    {
        $this->validate();
        if (! $this->hasValidPublicNetworkConfiguration()) {
            return null;
        }

        try {
            $this->authorize('create', Server::class);

            if (Team::serverLimitReached()) {
                return $this->dispatch('error', 'You have reached the server limit for your subscription.');
            }

            $input = [
                'server_name' => $this->server_name,
                'selected_region' => $this->selected_region,
                'selected_plan' => $this->selected_plan,
                'selected_os_id' => $this->selected_os_id,
                'private_key_id' => $this->private_key_id,
                'selectedVultrSshKeyIds' => $this->selectedVultrSshKeyIds,
                'enable_ipv6' => $this->enable_ipv6,
                'disable_public_ipv4' => $this->disable_public_ipv4,
                'cloud_init_script' => $this->cloud_init_script,
                'save_cloud_init_script' => $this->save_cloud_init_script,
                'cloud_init_script_name' => $this->cloud_init_script_name,
            ];
            if (ProvisionVultrServer::savesCloudInitScript($input)) {
                $this->authorize('create', CloudInitScript::class);
            }

            $server = ProvisionVultrServer::run($input, $this->selected_token_id, $this->getVultrToken(), currentTeam()->id, $this->scan_images === 'on');

            if ($this->from_onboarding) {
                currentTeam()->update([
                    'show_boarding' => false,
                ]);
                refreshSession();
            }

            return redirectRoute($this, 'server.show', [$server->uuid]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.new.by-vultr');
    }

    private function hasValidPublicNetworkConfiguration(): bool
    {
        $error = ProvisionVultrServer::publicNetworkError($this->disable_public_ipv4, $this->enable_ipv6);
        if ($error === null) {
            return true;
        }

        $this->addError('enable_ipv6', $error);

        return false;
    }
}

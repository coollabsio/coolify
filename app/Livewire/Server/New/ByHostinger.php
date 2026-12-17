<?php

namespace App\Livewire\Server\New;

use App\Actions\Server\NewServer\HostingerPurchaseNotSaved;
use App\Actions\Server\NewServer\ProvisionHostingerServer;
use App\Livewire\Server\New\Concerns\AuthorizesCloudProviderAccess;
use App\Livewire\Server\New\Concerns\SetsImageScanning;
use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ByHostinger extends Component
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

    public array $data_centers = [];

    public array $templates = [];

    public array $catalog_items = [];

    public array $hostinger_public_keys = [];

    public array $post_install_scripts = [];

    public ?int $selected_data_center_id = null;

    public ?int $selected_template_id = null;

    public ?int $selected_os_template_id = null;

    public ?int $selected_app_template_id = null;

    public ?string $selected_price_id = null;

    public array $selected_public_key_ids = [];

    public ?int $selected_post_install_script_id = null;

    public string $server_name = '';

    public ?int $private_key_id = null;

    public bool $enable_backups = false;

    public bool $loading_data = false;

    public ?string $provider_data_error = null;

    public bool $from_onboarding = false;

    public function mount(?string $selectedTokenUuid = null): mixed
    {
        try {
            $this->authorize('viewAny', CloudProviderToken::class);
            $this->loadTokens();
            $this->selectTokenFromUrl($selectedTokenUuid);
            $this->server_name = generate_random_name();
            $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();

            if ($this->private_keys->isNotEmpty()) {
                $this->private_key_id = $this->private_keys->first()->id;
            }

            if ($this->selectedTokenUuid) {
                $this->current_step = 2;
                $this->loading_data = true;
            }

            return null;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getListeners(): array
    {
        return [
            'tokenAdded.hostinger' => 'handleTokenAdded',
            'privateKeyCreated' => 'handlePrivateKeyCreated',
            'modalClosed' => 'resetSelection',
        ];
    }

    protected function rules(): array
    {
        $rules = [
            'selected_token_id' => ['required', 'integer', Rule::exists('cloud_provider_tokens', 'id')->where('team_id', currentTeam()->id)],
        ];

        if ($this->current_step === 2) {
            $rules = array_merge($rules, ProvisionHostingerServer::rules(currentTeam()->id));
        }

        return $rules;
    }

    protected function messages(): array
    {
        return [
            'selected_token_id.required' => 'Please select a Hostinger token.',
            'selected_token_id.exists' => 'Selected token not found.',
        ];
    }

    public function loadTokens(): void
    {
        $this->available_tokens = CloudProviderToken::ownedByCurrentTeam()
            ->where('provider', 'hostinger')
            ->get();
    }

    public function handleTokenAdded(int $tokenId): mixed
    {
        $this->loadTokens();
        $this->selected_token_id = $tokenId;

        return $this->nextStep();
    }

    public function handlePrivateKeyCreated(int $keyId): void
    {
        $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();
        $this->private_key_id = $keyId;
        $this->resetErrorBag('private_key_id');
    }

    public function resetSelection(): void
    {
        $this->selected_token_id = null;
        $this->current_step = 1;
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
                        'type' => 'hostinger',
                        'token_uuid' => $token->uuid,
                    ], navigate: true);
                }
            }

            $this->current_step = 2;
            $this->loading_data = true;

            return null;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function loadHostingerData(): void
    {
        $token = $this->getHostingerToken();

        if (! $token) {
            $this->loading_data = false;
            $this->dispatch('error', 'Please select a valid Hostinger token.');

            return;
        }

        $this->loading_data = true;
        $this->provider_data_error = null;

        try {
            $providerData = ProvisionHostingerServer::providerData($token);
            $this->data_centers = $providerData['dataCenters'];
            $this->templates = $providerData['templates'];
            $this->catalog_items = $providerData['catalogItems'];
            $this->hostinger_public_keys = $providerData['publicKeys'];
            $this->post_install_scripts = $providerData['postInstallScripts'];
            $this->selectDefaultTemplate();
        } catch (\Throwable $e) {
            $this->provider_data_error = $e->getMessage();
            $this->dispatch('error', $this->provider_data_error);
        } finally {
            $this->loading_data = false;
        }
    }

    public function updatedSelectedOsTemplateId(): void
    {
        if ($this->selected_os_template_id !== null) {
            $this->selected_app_template_id = null;
        }

        $this->selected_template_id = $this->selected_os_template_id ?? $this->selected_app_template_id;
    }

    public function updatedSelectedAppTemplateId(): void
    {
        if ($this->selected_app_template_id !== null) {
            $this->selected_os_template_id = null;
        }

        $this->selected_template_id = $this->selected_app_template_id ?? $this->selected_os_template_id;
    }

    /**
     * Plain operating system templates.
     */
    public function getOsTemplatesProperty(): array
    {
        return ProvisionHostingerServer::osTemplates($this->templates);
    }

    /**
     * Operating system templates that also install an application or control panel.
     */
    public function getAppTemplatesProperty(): array
    {
        return ProvisionHostingerServer::appTemplates($this->templates);
    }

    public function getPriceOptionsProperty(): array
    {
        return ProvisionHostingerServer::priceOptions($this->catalog_items);
    }

    public function getSelectedPriceProperty(): ?array
    {
        return collect($this->priceOptions)->firstWhere('id', $this->selected_price_id);
    }

    public function priceLabel(array $price): string
    {
        return ProvisionHostingerServer::priceLabel($price);
    }

    public function submit(): mixed
    {
        $this->validate();

        try {
            $this->authorize('create', Server::class);

            if (Team::serverLimitReached()) {
                return $this->dispatch('error', 'You have reached the server limit for your subscription.');
            }

            try {
                $server = ProvisionHostingerServer::run([
                    'server_name' => $this->server_name,
                    'selected_data_center_id' => $this->selected_data_center_id,
                    'selected_template_id' => $this->selected_template_id,
                    'selected_price_id' => $this->selected_price_id,
                    'private_key_id' => $this->private_key_id,
                    'enable_backups' => $this->enable_backups,
                    'selected_public_key_ids' => $this->selected_public_key_ids,
                    'selected_post_install_script_id' => $this->selected_post_install_script_id,
                ], $this->selected_token_id, $this->getHostingerToken(), currentTeam()->id, $this->scan_images === 'on');
            } catch (ValidationException $e) {
                // A selection that Hostinger no longer offers: the field errors, without a toast.
                foreach ($e->errors() as $field => $messages) {
                    $this->addError($field, $messages[0]);
                }

                return null;
            }

            if ($this->from_onboarding) {
                currentTeam()->update(['show_boarding' => false]);
                refreshSession();
            }

            return redirectRoute($this, 'server.show', [$server->uuid]);
        } catch (HostingerPurchaseNotSaved $e) {
            $this->dispatch('error', $e->getMessage());

            return handleError($e->getPrevious(), $this);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function selectTokenFromUrl(?string $selectedTokenUuid): void
    {
        if (! $selectedTokenUuid) {
            return;
        }

        $token = $this->available_tokens->firstWhere('uuid', $selectedTokenUuid);

        if ($token) {
            $this->selectedTokenUuid = $selectedTokenUuid;
            $this->selected_token_id = $token->id;
        }
    }

    private function getHostingerToken(): string
    {
        $token = $this->available_tokens->firstWhere('id', $this->selected_token_id);

        return $token?->token ?? '';
    }

    private function selectDefaultTemplate(): void
    {
        if ($this->selected_template_id !== null) {
            return;
        }

        $defaultTemplateId = ProvisionHostingerServer::defaultTemplateId($this->templates);

        if ($defaultTemplateId !== null) {
            $this->selected_os_template_id = $defaultTemplateId;
            $this->selected_template_id = $this->selected_os_template_id;
        }
    }

    public function render()
    {
        return view('livewire.server.new.by-hostinger');
    }
}

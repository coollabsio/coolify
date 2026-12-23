<?php

namespace App\Livewire\Security;

use App\Actions\CloudProviderToken\CreateCloudProviderToken;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Livewire\Server\CloudProviderToken\Show as ServerCloudProviderTokenShow;
use App\Livewire\Server\New\ByDigitalOcean;
use App\Livewire\Server\New\ByHetzner;
use App\Livewire\Server\New\ByHostinger;
use App\Models\CloudProviderToken;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class CloudProviderTokenForm extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    public bool $modal_mode = false;

    public string $provider = 'hetzner';

    public bool $provider_locked = false;

    public string $token = '';

    public string $name = '';

    public ?string $description = null;

    public function mount(?string $provider = null): void
    {
        $this->provider_locked = filled($provider);
        $this->provider = $provider ?? 'hetzner';

        try {
            $this->authorize('create', CloudProviderToken::class);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    protected function rules(): array
    {
        return CreateCloudProviderToken::rules();
    }

    protected function messages(): array
    {
        return CreateCloudProviderToken::messages();
    }

    public function addToken()
    {
        $this->authorize('create', CloudProviderToken::class);
        $this->validate();

        try {
            $teamId = $this->mountedTeamId();

            $savedToken = CreateCloudProviderToken::run([
                'provider' => $this->provider,
                'token' => $this->token,
                'name' => $this->name,
                'description' => $this->description,
            ], $teamId);
            if ($savedToken === null) {
                return $this->dispatch('error', 'Invalid API token. Please check your token and try again.');
            }

            $this->reset(['token', 'name', 'description']);

            // Dispatch event with token ID so parent components can react
            $this->dispatch('tokenAdded', tokenId: $savedToken->id);
            $this->dispatch('tokenAdded', tokenId: $savedToken->id)->to(CloudProviderTokens::class);

            if ($savedToken->provider === 'digitalocean') {
                $this->dispatch('tokenAdded.digitalocean', tokenId: $savedToken->id)->to(ByDigitalOcean::class);
                $this->dispatch('tokenAdded.digitalocean', tokenId: $savedToken->id)->to(ServerCloudProviderTokenShow::class);
            }

            if ($savedToken->provider === 'hetzner') {
                $this->dispatch('tokenAdded.hetzner', tokenId: $savedToken->id)->to(ByHetzner::class);
                $this->dispatch('tokenAdded.hetzner', tokenId: $savedToken->id)->to(ServerCloudProviderTokenShow::class);
            }

            if ($savedToken->provider === 'hostinger') {
                $this->dispatch('tokenAdded.hostinger', tokenId: $savedToken->id)->to(ByHostinger::class);
                $this->dispatch('tokenAdded.hostinger', tokenId: $savedToken->id)->to(ServerCloudProviderTokenShow::class);
            }

            if ($this->modal_mode) {
                $this->dispatch('close-modal');
            }

            $this->dispatch('success', 'Cloud provider token added successfully.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.security.cloud-provider-token-form');
    }
}

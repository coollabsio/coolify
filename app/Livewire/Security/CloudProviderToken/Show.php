<?php

namespace App\Livewire\Security\CloudProviderToken;

use App\Actions\CloudProviderToken\CheckCloudProviderToken;
use App\Actions\CloudProviderToken\DeleteCloudProviderToken;
use App\Actions\CloudProviderToken\UpdateCloudProviderToken;
use App\Models\CloudProviderToken;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public CloudProviderToken $cloudProviderToken;

    public bool $modalMode = false;

    public string $name = '';

    public ?string $description = null;

    protected function rules(): array
    {
        return UpdateCloudProviderToken::rules();
    }

    protected function messages(): array
    {
        return UpdateCloudProviderToken::messages();
    }

    public function mount(string $cloud_token_uuid, bool $modalMode = false): void
    {
        $this->modalMode = $modalMode;
        try {
            $this->cloudProviderToken = CloudProviderToken::ownedByCurrentTeam()
                ->whereUuid($cloud_token_uuid)
                ->firstOrFail();

            $this->authorize('view', $this->cloudProviderToken);

            $this->name = $this->cloudProviderToken->name;
            $this->description = $this->cloudProviderToken->description;
        } catch (AuthorizationException) {
            abort(403, 'You do not have permission to view this cloud token.');
        } catch (\Throwable) {
            abort(404);
        }
    }

    public function save(): void
    {
        $this->authorize('update', $this->cloudProviderToken);
        $this->validate();

        UpdateCloudProviderToken::run($this->cloudProviderToken, $this->name, $this->description);

        $this->dispatch('success', 'Cloud provider token updated.');
        $this->dispatch('securityResourceChanged');
    }

    public function validateToken(): void
    {
        $this->authorize('view', $this->cloudProviderToken);

        $isValid = CheckCloudProviderToken::run($this->cloudProviderToken);

        $this->dispatch(...CheckCloudProviderToken::resultToast($this->cloudProviderToken->provider, $isValid));
    }

    public function delete(): mixed
    {
        $this->authorize('delete', $this->cloudProviderToken);

        $error = DeleteCloudProviderToken::run($this->cloudProviderToken);
        if ($error !== null) {
            $this->dispatch('error', $error);

            return null;
        }

        if ($this->modalMode) {
            $this->dispatch('securityResourceChanged');
            $this->dispatch('close-modal');

            return null;
        }

        return redirectRoute($this, 'security.cloud-tokens');
    }

    public function providerName(): string
    {
        return CheckCloudProviderToken::providerName($this->cloudProviderToken->provider);
    }

    public function render()
    {
        return view('livewire.security.cloud-provider-token.show');
    }
}

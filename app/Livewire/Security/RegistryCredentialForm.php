<?php

namespace App\Livewire\Security;

use App\Actions\RegistryCredential\SaveRegistryCredential;
use App\Models\RegistryCredential;
use App\Services\DockerRegistryLogins;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;

/** Creates a registry credential, or edits one when it gets its UUID. */
class RegistryCredentialForm extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public ?string $registry_credential_uuid = null;

    public string $name = '';

    public string $registry = DockerRegistryLogins::DOCKER_HUB;

    public string $username = '';

    public string $password = '';

    public function mount(?string $registry_credential_uuid = null): void
    {
        if ($registry_credential_uuid === null) {
            $this->authorize('create', RegistryCredential::class);

            return;
        }
        $credential = $this->credential($registry_credential_uuid);
        $this->authorize('update', $credential);
        $this->registry_credential_uuid = $credential->uuid;
        $this->name = $credential->name;
        $this->registry = $credential->registry;
        $this->username = $credential->username;
    }

    public function save(): void
    {
        $credential = $this->registry_credential_uuid === null ? null : $this->credential($this->registry_credential_uuid);
        $credential === null ? $this->authorize('create', RegistryCredential::class) : $this->authorize('update', $credential);

        $this->registry = DockerRegistryLogins::normalizeRegistry($this->registry);
        SaveRegistryCredential::run((int) currentTeam()->id, $credential, $this->only(['name', 'registry', 'username', 'password']));

        if ($credential === null) {
            $this->reset(['name', 'registry', 'username']);
        }
        $this->password = '';
        $this->resetErrorBag();
        $this->dispatch('registryCredentialSaved');
        $this->dispatch('close-modal');
        $this->dispatch('success', 'Registry credential saved.');
    }

    private function credential(string $uuid): RegistryCredential
    {
        return RegistryCredential::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }

    public function render(): View
    {
        return view('livewire.security.registry-credential-form');
    }
}

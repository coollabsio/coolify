<?php

namespace App\Livewire\Storage;

use App\Actions\Storage\ResetS3StorageHostKey;
use App\Actions\Storage\TestS3StorageConnection;
use App\Actions\Storage\UpdateS3Storage;
use App\Enums\BackupStorageType;
use App\Livewire\Storage\Concerns\SelectsSftpLogin;
use App\Models\S3Storage;
use App\Support\DomainUrlParts;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\On;
use Livewire\Component;

class Form extends Component
{
    use AuthorizesRequests;
    use SelectsSftpLogin;

    public S3Storage $storage;

    // Explicit properties
    public ?string $name = null;

    public ?string $description = null;

    public string $endpoint;

    public array $endpointParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $endpointPartsChanged = false;

    /**
     * Host, port, and directory of an SFTP or FTPS storage.
     *
     * @var array{host: string, port: string, path: string}
     */
    public array $serverParts = ['host' => '', 'port' => '', 'path' => ''];

    public ?string $bucket = null;

    public string $region;

    public bool $usePathStyleEndpoint = true;

    public bool $usePathStyleEndpointChanged = false;

    public bool $skipTlsVerification = false;

    public string $key;

    /**
     * A new secret key or password. The saved one never goes to the browser; empty keeps it.
     */
    public string $secret = '';

    public bool $hasSavedSecret = false;

    public ?bool $isUsable = null;

    public bool $isPasswordHiddenForMember = false;

    protected function rules(): array
    {
        return UpdateS3Storage::rules($this->storage, $this->hasSavedSecret, $this->sftpAuth === 'key');
    }

    protected function messages(): array
    {
        return UpdateS3Storage::messages($this->storage);
    }

    protected function validationAttributes(): array
    {
        return UpdateS3Storage::attributes($this->storage);
    }

    /**
     * Builds the endpoint from the form fields of the storage type.
     */
    private function composeEndpoint(): void
    {
        $this->endpoint = UpdateS3Storage::composeEndpoint($this->storage, $this->endpoint, $this->endpointPartsChanged ? $this->endpointParts : null, $this->serverParts);
    }

    /**
     * The values of the form for UpdateS3Storage and TestS3StorageConnection.
     *
     * @return array{name: string|null, description: string|null, endpoint: string, bucket: string|null, region: string, usePathStyleEndpoint: bool, skipTlsVerification: bool, key: string, secret: string, privateKeyId: int|null, isUsable: bool|null}
     */
    private function formValues(): array
    {
        return [
            'name' => $this->name,
            'description' => $this->description,
            'endpoint' => $this->endpoint,
            'bucket' => $this->bucket,
            'region' => $this->region,
            'usePathStyleEndpoint' => $this->usePathStyleEndpoint,
            'skipTlsVerification' => $this->skipTlsVerification,
            'key' => $this->key,
            'secret' => $this->secret,
            'privateKeyId' => $this->selectedPrivateKeyId(),
            'isUsable' => $this->isUsable,
        ];
    }

    /**
     * Sync data FROM the model TO the properties (on load/refresh).
     */
    private function syncData(): void
    {
        $this->name = $this->storage->name;
        $this->description = $this->storage->description;
        $this->endpoint = $this->storage->endpoint;
        $this->endpointParts = DomainUrlParts::split($this->endpoint);
        $this->endpointPartsChanged = false;
        $this->serverParts = S3Storage::splitServerEndpoint($this->endpoint);
        $this->bucket = $this->storage->bucket;
        $this->region = $this->storage->region;
        $this->usePathStyleEndpoint = $this->storage->usesPathStyleEndpoint();
        // A saved style that detection would not pick is a user choice, so keep it when the endpoint changes.
        $this->usePathStyleEndpointChanged = $this->usePathStyleEndpoint !== S3Storage::detectPathStyleEndpoint($this->endpoint);
        $this->skipTlsVerification = (bool) $this->storage->skip_tls_verification;
        $canSeeCredentials = auth()->user()?->can('update', $this->storage) ?? false;
        $this->key = $canSeeCredentials ? $this->storage->key : '';
        $this->secret = '';
        $this->hasSavedSecret = $canSeeCredentials && filled($this->storage->secret);
        $this->privateKeyId = $this->storage->private_key_id;
        $this->sftpAuth = $this->privateKeyId ? 'key' : 'password';
        $this->isUsable = $this->storage->is_usable;
    }

    public function render(): View
    {
        $isSftp = $this->storage->type === BackupStorageType::Sftp;

        return view('livewire.storage.form', [
            'privateKeys' => $isSftp ? $this->privateKeyOptions($this->storage->team_id) : [],
            'publicKey' => $isSftp ? $this->selectedPublicKey($this->storage->team_id) : null,
        ]);
    }

    public function mount()
    {
        $this->syncData();

        $this->isPasswordHiddenForMember = ! (auth()->user()?->can('update', $this->storage) ?? false);
    }

    public function testConnection()
    {
        try {
            $this->authorize('validateConnection', $this->storage);
            $this->composeEndpoint();
            $result = TestS3StorageConnection::run($this->storage, $this->formValues());
        } catch (\Throwable $e) {
            $this->dispatch('storage-status-changed', isUsable: $this->isUsable);

            return $this->dispatch('error', 'Failed to test connection.', $e->getMessage());
        }

        $this->isUsable = $result['isUsable'];
        if ($result['usePathStyleEndpoint'] !== null) {
            $this->usePathStyleEndpoint = $result['usePathStyleEndpoint'];
        }
        $this->dispatch('storage-status-changed', isUsable: $this->isUsable);
        if (! $result['ok']) {
            return $this->dispatch('error', 'Failed to test connection.', $result['description']);
        }

        return $this->dispatch('success', 'Connection is working.', $result['description']);
    }

    #[On('submitStorage')]
    public function submit()
    {
        try {
            $this->authorize('update', $this->storage);
            $this->composeEndpoint();

            $this->validate();
            UpdateS3Storage::run($this->storage, $this->formValues());

            $this->isUsable = true;
            $this->secret = '';
            $this->hasSavedSecret = filled($this->storage->secret);
            $this->usePathStyleEndpoint = $this->storage->usesPathStyleEndpoint();
            $this->dispatch('name-changed', uuid: $this->storage->uuid, name: $this->storage->name);

            $this->dispatch('success', 'Storage settings updated and connection verified.');
        } catch (\Throwable $e) {
            // Refresh the model to revert UI to database values after rollback
            $this->storage->refresh();
            $this->syncData();

            return handleError($e, $this);
        }
    }

    /**
     * Removes the saved SFTP host key, for a server whose key changed on purpose. The next connection test that an admin
     * starts (Validate) saves the key that the server presents then; backups do not.
     */
    public function resetHostKey(): void
    {
        $this->authorize('update', $this->storage);

        ResetS3StorageHostKey::run($this->storage);
        $this->isUsable = false;
        $this->dispatch('storage-status-changed', isUsable: false);
        $this->dispatch('success', 'Host key removed.', 'Validate the connection to save the current host key of the server.');
    }

    public function updatedEndpointParts(): void
    {
        $this->endpointPartsChanged = true;
        if (! $this->usePathStyleEndpointChanged) {
            $this->usePathStyleEndpoint = S3Storage::detectPathStyleEndpoint(DomainUrlParts::compose(...$this->endpointParts));
        }
    }

    public function updatedUsePathStyleEndpoint(): void
    {
        $this->usePathStyleEndpointChanged = true;
    }
}

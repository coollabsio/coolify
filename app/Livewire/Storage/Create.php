<?php

namespace App\Livewire\Storage;

use App\Actions\Storage\CreateS3Storage;
use App\Enums\BackupStorageType;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Livewire\Storage\Concerns\SelectsSftpLogin;
use App\Models\S3Storage;
use App\Support\DomainUrlParts;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;
    use SelectsSftpLogin;

    public string $type = 's3';

    public string $name;

    public string $description;

    public string $region = 'us-east-1';

    public string $key;

    public string $secret = '';

    public string $bucket = '';

    public string $endpoint = '';

    public bool $usePathStyleEndpoint = true;

    public bool $usePathStyleEndpointChanged = false;

    public bool $skipTlsVerification = false;

    public array $endpointParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $endpointPartsChanged = false;

    /**
     * Host, port, and directory of an SFTP or FTPS storage.
     *
     * @var array{host: string, port: string, path: string}
     */
    public array $serverParts = ['host' => '', 'port' => '', 'path' => ''];

    public S3Storage $storage;

    public function submit()
    {
        try {
            $this->authorize('create', S3Storage::class);
            $teamId = $this->mountedTeamId();

            $type = $this->storageType();
            if ($this->endpointPartsChanged) {
                $this->endpoint = DomainUrlParts::compose(...$this->endpointParts);
            }
            try {
                $this->storage = CreateS3Storage::run([
                    'type' => $this->type,
                    'name' => $this->name ?? null,
                    'description' => $this->description ?? null,
                    'region' => $this->region,
                    'key' => $this->key ?? null,
                    'secret' => $this->secret,
                    'bucket' => $this->bucket,
                    'endpoint' => $this->endpoint,
                    'serverParts' => $this->serverParts,
                    'sftpAuth' => $this->sftpAuth,
                    'privateKeyId' => $this->privateKeyId,
                    'usePathStyleEndpoint' => $this->usePathStyleEndpoint,
                    'skipTlsVerification' => $this->skipTlsVerification,
                ], $teamId);
            } catch (ValidationException $e) {
                throw $e;
            } catch (\Throwable $e) {
                // The S3-only fields are cleared once the form of another type is valid.
                if ($type !== BackupStorageType::S3) {
                    $this->bucket = '';
                    $this->region = 'us-east-1';
                    $this->skipTlsVerification = false;
                }
                throw $e;
            }

            return redirectRoute($this, 'storage.show', [$this->storage->uuid]);
        } catch (\Throwable $e) {
            $this->dispatch('error', 'Failed to create storage.', CreateS3Storage::errorDescription($e));
        }
    }

    public function render(): View
    {
        $teamId = $this->mountedTeamId;
        $listsPrivateKeys = $teamId !== null && $this->type === BackupStorageType::Sftp->value;

        return view('livewire.storage.create', [
            'privateKeys' => $listsPrivateKeys ? $this->privateKeyOptions($teamId) : [],
            'publicKey' => $listsPrivateKeys ? $this->selectedPublicKey($teamId) : null,
        ]);
    }

    public function storageType(): BackupStorageType
    {
        return BackupStorageType::tryFrom($this->type) ?? BackupStorageType::S3;
    }

    public function updatedType(): void
    {
        $this->resetValidation();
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

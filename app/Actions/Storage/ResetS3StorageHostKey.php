<?php

namespace App\Actions\Storage;

use App\Models\S3Storage;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Removes the saved SFTP host key, for a server whose key changed on purpose. The next connection test that an admin
 * starts (Validate) saves the key that the server presents then; backups do not. The Livewire storage form
 * (Livewire\Storage\Form) and its Svelte version (Web\Storage\StorageShowController) use this action. The caller
 * authorizes `update`.
 */
class ResetS3StorageHostKey
{
    use AsAction;

    public function handle(S3Storage $storage): void
    {
        $storage->forceFill(['sftp_host_key' => null, 'is_usable' => false])->save();
    }
}

<?php

namespace App\Actions\Service;

use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Index::deleteApplication() / deleteDatabase() and their Svelte endpoint: removes the container
 * of a compose application or database, deletes the record, and writes the audit log. The caller authorizes `delete`
 * and confirms the password.
 */
class DeleteServiceSubResource
{
    use AsAction;

    /**
     * @return bool Whether the container was removed (false: the server did not respond; it is removed on the next start).
     */
    public function handle(ServiceApplication|ServiceDatabase $resource): bool
    {
        $containerRemoved = app(DeleteService::class)->removeSubresourceContainer($resource);
        $resource->delete();
        AuditServiceSubResource::run('deleted', $resource, ['container_removed' => $containerRemoved]);

        return $containerRemoved;
    }
}

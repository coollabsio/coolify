<?php

namespace App\Actions\Service;

use App\Models\ServiceDatabase;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Index::persistPublicAccess() and its Svelte endpoint: saves whether a compose database is
 * public and its public port, and writes the audit log. The caller starts or stops the database proxy.
 */
class UpdateServiceDatabasePublicAccess
{
    use AsAction;

    public function handle(ServiceDatabase $database, bool $isPublic, mixed $publicPort, mixed $publicPortTimeout): void
    {
        $database->fill([
            'is_public' => $isPublic,
            'public_port' => $publicPort ?: null,
            'public_port_timeout' => $publicPortTimeout ?: null,
        ]);
        $changedFields = auditChangedFields($database);
        $database->save();
        AuditServiceSubResource::updated($database, $changedFields, [
            'is_public' => (bool) $database->is_public,
            'public_port' => $database->public_port,
        ]);
    }
}

<?php

namespace App\Actions\Service;

use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The audit log entries of the settings of a compose application or database of a service (Livewire
 * Project\Service\Index and Sections\ServiceStackResources): `ui.service_{application|database}.{action}`, with the
 * context of `api.service_database.updated`.
 */
class AuditServiceSubResource
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $extra
     */
    public function handle(string $action, ServiceApplication|ServiceDatabase $resource, array $extra = []): void
    {
        $resourceKey = $resource instanceof ServiceApplication ? 'service_application' : 'service_database';
        $service = $resource->service;

        auditLog("ui.{$resourceKey}.{$action}", [
            'team_id' => $service?->team()?->id,
            'service_uuid' => $service?->uuid,
            'service_name' => $service?->name,
            "{$resourceKey}_uuid" => $resource->uuid,
            "{$resourceKey}_name" => $resource->name,
            ...$extra,
        ]);
    }

    /**
     * Records `ui.service_{application|database}.updated` with the attributes that the save changed.
     *
     * @param  array<int, string>  $changedFields  Fields changed by the save, captured before it.
     * @param  array<string, mixed>  $extra
     */
    public static function updated(ServiceApplication|ServiceDatabase $resource, array $changedFields, array $extra = []): void
    {
        if ($changedFields === []) {
            return;
        }

        self::run('updated', $resource, ['changed_fields' => $changedFields, ...$extra]);
    }
}

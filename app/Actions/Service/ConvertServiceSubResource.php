<?php

namespace App\Actions\Service;

use App\Actions\Database\StopDatabaseProxy;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Index::convertToDatabase() / convertToApplication() and their Svelte endpoint: turns a
 * compose application into a compose database or back. The caller authorizes `update`.
 */
class ConvertServiceSubResource
{
    use AsAction;

    /**
     * @throws \Exception When the service already has a resource of the other type with this name.
     */
    public function handle(ServiceApplication|ServiceDatabase $resource): ServiceApplication|ServiceDatabase
    {
        $service = $resource->service;
        $attributes = fn () => [
            'name' => $resource->name,
            'human_name' => $resource->human_name,
            'description' => $resource->description,
            'exclude_from_status' => $resource->exclude_from_status,
            'is_log_drain_enabled' => $resource->is_log_drain_enabled,
            'image' => $resource->image,
            'service_id' => $service->id,
            'is_migrated' => true,
        ];

        if ($resource instanceof ServiceApplication) {
            if ($service->databases()->where('name', $resource->name)->exists()) {
                throw new \Exception('A database with this name already exists.');
            }
            $serviceDatabase = DB::transaction(function () use ($service, $resource, $attributes) {
                $serviceDatabase = $service->databases()->create($attributes());
                $resource->delete();

                return $serviceDatabase;
            });
            AuditServiceSubResource::run('converted_to_database', $resource, [
                'service_database_uuid' => $serviceDatabase->uuid,
            ]);

            return $serviceDatabase;
        }

        // Check if application with same name already exists
        if ($service->applications()->where('name', $resource->name)->exists()) {
            throw new \Exception('An application with this name already exists.');
        }

        // The application has no public port, so the proxy of a public database must not keep forwarding to it.
        if ($resource->is_public) {
            StopDatabaseProxy::run($resource);
        }
        // A private database can have proxy files from the time when it was public.
        if ($service->server?->isFunctional()) {
            app(DeleteService::class)->removeProxyFolders($service, [$resource->uuid]);
        }

        $serviceApplication = DB::transaction(function () use ($service, $resource, $attributes) {
            $serviceApplication = $service->applications()->create($attributes());
            $resource->delete();

            return $serviceApplication;
        });
        AuditServiceSubResource::run('converted_to_application', $resource, [
            'service_application_uuid' => $serviceApplication->uuid,
        ]);

        return $serviceApplication;
    }
}

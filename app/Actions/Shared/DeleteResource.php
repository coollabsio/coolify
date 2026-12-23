<?php

namespace App\Actions\Shared;

use App\Jobs\DeleteResourceJob;
use App\Models\StandaloneSqlite;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Danger::delete() and its Svelte endpoint (Sections\DangerSection): deletes an application,
 * a standalone database, or a service. The caller checks the password and authorizes `delete` on the resource.
 */
class DeleteResource
{
    use AsAction;

    /** The options of the confirmation dialog, in its order (the Livewire properties of Danger). */
    public const OPTIONS = ['delete_volumes', 'delete_connected_networks', 'delete_configurations', 'docker_cleanup', 'delete_backups'];

    /**
     * Why the resource cannot be deleted now, or null.
     */
    public static function blocker(Model $resource): ?string
    {
        if ($resource instanceof StandaloneSqlite && $resource->hasConnectedApplications()) {
            return 'This database volume is mounted by '.$resource->connectedApplicationNames()->implode(', ').'. Remove those mounts before deleting the database.';
        }

        return null;
    }

    public function handle(
        Model $resource,
        bool $deleteVolumes,
        bool $deleteConnectedNetworks,
        bool $deleteConfigurations,
        bool $dockerCleanup,
        bool $deleteBackups,
    ): void {
        // Soft delete first, so the environment page after the redirect does not list the resource.
        $resource->delete();
        DeleteResourceJob::dispatch(
            $resource,
            $deleteVolumes,
            $deleteConnectedNetworks,
            $deleteConfigurations,
            $dockerCleanup,
            deleteBackups: $deleteBackups,
        );
    }
}

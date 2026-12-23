<?php

namespace App\Actions\ImageScan;

use App\Models\Application;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Stops replacing the image of a Compose service: the next deploy uses the image of the compose file again.
 * Returns the toast as the arguments of a Livewire dispatch, or null when the service has no override.
 */
class RemoveComposeImageOverride
{
    use AsAction;

    /**
     * @return array{0: string, 1: string}|null
     */
    public function handle(Model $resource, string $service, User $user): ?array
    {
        Gate::forUser($user)->authorize('update', $resource);
        abort_unless($resource instanceof Application && $resource->build_pack === 'dockercompose', 404);
        if ($resource->destination?->server?->isTransferredAway()) {
            return ['error', 'Another Coolify instance manages this server now.'];
        }

        $overrides = (array) $resource->docker_compose_image_overrides;
        if (! isset($overrides[$service])) {
            return null;
        }
        unset($overrides[$service]);
        $resource->docker_compose_image_overrides = $overrides === [] ? null : $overrides;
        $resource->save();

        auditLog('ui.image_scan.image_override_removed', [
            'team_id' => $resource->team()?->id,
            'resource_type' => $resource->getMorphClass(),
            'resource_uuid' => (string) $resource->uuid,
            'service' => $service,
            'user_id' => $user->id,
        ]);

        return ['success', 'The next deploy uses the image of the compose file.'];
    }
}

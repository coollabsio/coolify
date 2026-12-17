<?php

namespace App\Actions\Destination;

use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the name of a destination and writes the audit log. The Livewire destination page (Livewire\Destination\Show)
 * and its Svelte version (Web\Destination\DestinationShowController) use this action. The caller authorizes `update`
 * and validates the name with NAME_RULES.
 */
class UpdateDestination
{
    use AsAction;

    public const NAME_RULES = ['string', 'required'];

    public function handle(StandaloneDocker|SwarmDocker $destination, string $name): void
    {
        $destination->name = $name;
        $changedFields = auditChangedFields($destination);
        $destination->save();
        if ($changedFields !== []) {
            auditLog('ui.destination.updated', self::auditContext($destination, [
                'changed_fields' => $changedFields,
            ]));
        }
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    public static function auditContext(StandaloneDocker|SwarmDocker $destination, array $context = []): array
    {
        return array_merge([
            'team_id' => $destination->server?->team_id,
            'destination_uuid' => $destination->uuid,
            'destination_name' => $destination->name,
            'destination_type' => $destination instanceof SwarmDocker ? 'swarm' : 'standalone',
            'server_uuid' => $destination->server?->uuid,
        ], $context);
    }
}

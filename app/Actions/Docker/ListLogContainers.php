<?php

namespace App\Actions\Docker;

use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use App\Support\RuntimeLogTargets;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The containers of a resource on one server for the runtime logs page: Livewire Project\Shared\Logs and its Svelte
 * endpoint (Web\Resource\ResourceLogsController::targets()). Only the fields that the log selection reads
 * (RuntimeLogTargets::containerFields()), because the list goes to the browser.
 */
class ListLogContainers
{
    use AsAction;

    /**
     * @return array{containers: array<int|string, array<string, mixed>>, error: string|null}
     */
    public function handle(Server $server, Model $resource): array
    {
        if (! $server->isFunctional()) {
            return ['containers' => [], 'error' => null];
        }

        try {
            if ($server->isSwarm()) {
                return ['containers' => [[
                    'ID' => $resource->uuid,
                    'Names' => $resource->uuid.'_'.$resource->uuid,
                ]], 'error' => null];
            }

            // Docker labels differ by resource type:
            // applications → coolify.applicationUuid, services → coolify.serviceUuid, databases → coolify.databaseUuid
            $containers = match (true) {
                $resource instanceof Application => getCurrentApplicationContainerStatus($server, $resource, includePullrequests: true),
                $resource instanceof Service => getCurrentServiceContainerStatus($server, $resource),
                default => getCurrentDatabaseContainerStatus($server, $resource),
            };

            if ($containers && $containers->count() > 0) {
                return [
                    'containers' => $containers->sort()
                        ->filter(fn ($container): bool => is_array($container))
                        ->map(fn (array $container): array => RuntimeLogTargets::containerFields($container))
                        ->toArray(),
                    'error' => null,
                ];
            }

            return ['containers' => [], 'error' => null];
        } catch (\Exception $e) {
            // Keep the error for this server so the page does not report it as "no containers".
            return ['containers' => [], 'error' => $e->getMessage()];
        }
    }
}

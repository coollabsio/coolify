<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Traits\AuditsApplicationSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the Swarm settings of an application (replicas, placement constraints, worker nodes only). Used by Livewire
 * Project\Application\Swarm and the Svelte section (Sections\SwarmSection). The caller authorizes `update` and
 * validates the values.
 */
class SaveApplicationSwarmSettings
{
    use AsAction;
    use AuditsApplicationSettings;

    /**
     * The validation rules of the Livewire properties.
     */
    public const RULES = [
        'swarmReplicas' => ['required'],
        'swarmPlacementConstraints' => ['nullable'],
        'isSwarmOnlyWorkerNodes' => ['required'],
    ];

    /**
     * The values of the form, as Livewire Swarm loads them.
     *
     * @return array{swarmReplicas: int, swarmPlacementConstraints: ?string, isSwarmOnlyWorkerNodes: bool}
     */
    public static function fields(Application $application): array
    {
        return [
            'swarmReplicas' => (int) $application->swarm_replicas,
            'swarmPlacementConstraints' => $application->swarm_placement_constraints ? base64_decode($application->swarm_placement_constraints) : null,
            'isSwarmOnlyWorkerNodes' => (bool) $application->settings->is_swarm_only_worker_nodes,
        ];
    }

    public function handle(Application $application, int $replicas, ?string $placementConstraints, bool $onlyWorkerNodes): void
    {
        $application->swarm_replicas = $replicas;
        $application->swarm_placement_constraints = $placementConstraints ? base64_encode($placementConstraints) : null;
        $application->settings->is_swarm_only_worker_nodes = $onlyWorkerNodes;
        $application->save();
        $this->saveApplicationSettingsWithAudit($application);
    }
}

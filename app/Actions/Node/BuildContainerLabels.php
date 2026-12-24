<?php

namespace App\Actions\Node;

use App\Models\InstanceSettings;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;

class BuildContainerLabels
{
    use AsAction;

    /**
     * Sentinel finds the containers of a desired set entry by `coolify.workload`, the set ID. A
     * replica above instance 1 on a Node also has `coolify.replica-of`, under which Sentinel publishes
     * its endpoint, so ingress and internal DNS see it as the same workload (decision 0042).
     *
     * @return array<string, string>
     */
    public function handle(NodeWorkload $workload, NodeWorkloadRevision $revision, string $component, int $instance = 1): array
    {
        if ($revision->node_workload_id !== $workload->id) {
            throw new InvalidArgumentException('The revision does not belong to the workload.');
        }
        if (blank($component)) {
            throw new InvalidArgumentException('The workload component is required.');
        }

        return array_filter([
            'coolify.managed' => 'true',
            'coolify.instance' => InstanceSettings::get()->ensureInstanceUuid(),
            'coolify.workload' => $workload->setId($instance),
            'coolify.replica-of' => $instance > 1 ? $workload->uuid : null,
            'coolify.revision' => $revision->uuid,
            'coolify.component' => $component,
            'coolify.project' => $workload->project?->uuid,
            'coolify.environment' => $workload->environment?->uuid,
        ], fn (?string $value): bool => filled($value));
    }
}

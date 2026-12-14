<?php

namespace App\Actions\Node;

use App\Enums\NodeContainerSlot;
use App\Models\Node;
use App\Models\NodeWorkload;
use DomainException;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

class EnsureNodeWorkloadAddress
{
    use AsAction;

    /**
     * Assigns the workload address of a slot of the placement `(workload, Node, instance)` once, and
     * returns it. A missing placement is attached.
     */
    public function handle(Node $node, NodeWorkload $workload, NodeContainerSlot $slot = NodeContainerSlot::MAIN, int $instance = 1): string
    {
        $node->refresh();
        if ($node->team_id !== $workload->team_id || $node->node_cluster_id === null || blank($node->workload_cidr)) {
            throw new DomainException('The workload and server must belong to the same configured mesh.');
        }

        $column = $slot->addressColumn();

        return DB::transaction(function () use ($node, $workload, $column, $instance): string {
            $node = Node::query()->lockForUpdate()->findOrFail($node->id);
            $placement = DB::table('node_workload_nodes')
                ->where('node_id', $node->id)
                ->where('node_workload_id', $workload->id)
                ->where('instance', $instance);
            $assignment = (clone $placement)->first();
            if (filled($assignment?->{$column})) {
                return $assignment->{$column};
            }

            [$network] = explode('/', $node->workload_cidr);
            $base = (int) sprintf('%u', ip2long($network));
            $used = DB::table('node_workload_nodes')->where('node_id', $node->id)->get(['container_ip', 'next_container_ip'])
                ->flatMap(fn (object $row): array => [$row->container_ip, $row->next_container_ip])->filter()->all();
            $address = null;
            for ($offset = 2; $offset <= 254; $offset++) {
                $candidate = long2ip($base + $offset);
                if (! in_array($candidate, $used, true)) {
                    $address = $candidate;
                    break;
                }
            }
            if ($address === null) {
                throw new DomainException('No workload address is available on this server.');
            }

            // Keyed by the instance, so the address of another replica on this Node stays.
            if ($assignment === null) {
                $node->workloads()->attach($workload->id, [$column => $address, 'instance' => $instance]);
            } else {
                $placement->update([$column => $address, 'updated_at' => now()]);
            }

            return $address;
        });
    }
}

<?php

namespace App\Actions\Node;

use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Changes the internal DNS name of a cluster workload: `<name>.default.coolify.internal` in the
 * mesh. The name is unique in each cluster of the workload. Sentinel reads the name table from the
 * cluster network revision, so a new revision applies it without a redeploy.
 */
class RenameNodeWorkloadDnsName
{
    use AsAction;

    public const SUFFIX = '.default.coolify.internal';

    public const RULES = ['required', 'string', 'max:63', 'regex:/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/'];

    public const REGEX_MESSAGE = 'Use lowercase letters, numbers, and hyphens. Do not start or end with a hyphen.';

    /**
     * @param  string  $errorKey  The key of the validation errors, for example the Livewire property.
     * @return bool Whether the name changed.
     *
     * @throws ValidationException
     */
    public function handle(NodeWorkload $workload, string $dnsName, ?User $user = null, string $errorKey = 'internal_dns_name'): bool
    {
        $dnsName = strtolower(trim($dnsName));
        // A plain key, because the error key can contain dots (`dnsNames.<uuid>`) that the validator would read as nesting.
        $validator = Validator::make(['name' => $dnsName], ['name' => self::RULES], ['name.regex' => self::REGEX_MESSAGE], ['name' => 'internal DNS name']);
        if ($validator->fails()) {
            throw ValidationException::withMessages([$errorKey => $validator->errors()->get('name')]);
        }
        $clusterIds = $workload->clusterIds();
        if ($clusterIds === []) {
            throw new RuntimeException('The internal DNS name is assigned when the '.$workload->kindLabel().' is placed on a server.');
        }
        sort($clusterIds);

        // The names are unique in the cluster, so the check also sees the workloads that the access grants of the user hide.
        $changed = app(AccessResolver::class)->withoutVisibilityScope(fn (): bool => DB::transaction(function () use ($workload, $dnsName, $clusterIds, $errorKey): bool {
            // Serializes DNS name allocation per cluster (shared with EnsureNodeWorkloadDnsNames), so concurrent renames cannot both pass the collision check.
            NodeCluster::query()->whereKey($clusterIds)->orderBy('id')->lockForUpdate()->get();
            $locked = NodeWorkload::query()->whereKey($workload->id)->lockForUpdate()->firstOrFail();
            $hasCollision = NodeWorkload::query()
                ->whereKeyNot($locked->id)
                ->where('internal_dns_name', $dnsName)
                ->whereHas('nodes', fn ($query) => $query->whereIn('node_cluster_id', $clusterIds))
                ->exists();
            if ($hasCollision) {
                throw ValidationException::withMessages([$errorKey => 'This internal DNS name is already in use in this mesh.']);
            }
            if ($locked->internal_dns_name === $dnsName) {
                return false;
            }
            $locked->update(['internal_dns_name' => $dnsName]);

            return true;
        }));
        if (! $changed) {
            return false;
        }
        $workload->internal_dns_name = $dnsName;
        $workload->syncOriginalAttribute('internal_dns_name');
        NodeCluster::query()
            ->whereKey($clusterIds)
            ->get()
            ->each(fn (NodeCluster $cluster) => QueueNodeClusterNetworkRevision::run($cluster, $user));

        return true;
    }
}

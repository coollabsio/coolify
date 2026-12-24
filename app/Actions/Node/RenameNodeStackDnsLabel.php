<?php

namespace App\Actions\Node;

use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Changes the DNS label of a cluster stack: its services are reachable at
 * `<service>.<label>.coolify.internal`. The label is unique in the cluster and is not a
 * reserved namespace, as CreateClusterStack::uniqueLabel() picks it.
 *
 * The name table comes from the cluster network revision, so a new revision serves the new
 * names right away. The DNS search domain of a container is set at its deploy: the services
 * reach each other by their bare names again after the stack is redeployed.
 */
class RenameNodeStackDnsLabel
{
    use AsAction;

    /** Like CreateClusterStack::uniqueLabel(): a lowercase DNS label of at most 50 characters. */
    public const RULES = ['required', 'string', 'max:50', 'regex:/^[a-z0-9](?:[a-z0-9-]{0,48}[a-z0-9])?$/'];

    public const REGEX_MESSAGE = 'Use lowercase letters, numbers, and hyphens. Do not start or end with a hyphen.';

    /**
     * @param  string  $errorKey  The key of the validation errors, for example the Livewire property.
     * @return bool Whether the label changed.
     *
     * @throws ValidationException
     */
    public function handle(NodeStack $stack, string $label, ?User $user = null, string $errorKey = 'dns_label'): bool
    {
        $label = strtolower(trim($label));
        $validator = Validator::make(['label' => $label], ['label' => self::RULES], ['label.regex' => self::REGEX_MESSAGE], ['label' => 'stack DNS label']);
        if ($validator->fails()) {
            throw ValidationException::withMessages([$errorKey => $validator->errors()->get('label')]);
        }
        if (in_array($label, NodeStack::RESERVED_LABELS, true)) {
            throw ValidationException::withMessages([$errorKey => 'This label is reserved. Do not use '.implode(', ', NodeStack::RESERVED_LABELS).'.']);
        }

        $changed = DB::transaction(function () use ($stack, $label, $errorKey): bool {
            // Serializes label allocation per cluster, with the stack creation that holds the same lock.
            NodeCluster::query()->whereKey($stack->node_cluster_id)->lockForUpdate()->first();
            $locked = NodeStack::query()->withoutGlobalScopes()->whereKey($stack->id)->lockForUpdate()->firstOrFail();
            $taken = NodeStack::query()
                ->withoutGlobalScopes()
                ->where('node_cluster_id', $locked->node_cluster_id)
                ->whereKeyNot($locked->id)
                ->where('dns_label', $label)
                ->exists();
            if ($taken) {
                throw ValidationException::withMessages([$errorKey => 'Another stack of this cluster uses this label.']);
            }
            if ($locked->dns_label === $label) {
                return false;
            }
            $locked->update(['dns_label' => $label]);

            return true;
        });
        if (! $changed) {
            return false;
        }
        $stack->dns_label = $label;
        $stack->syncOriginalAttribute('dns_label');
        $cluster = NodeCluster::query()->find($stack->node_cluster_id);
        if ($cluster !== null) {
            QueueNodeClusterNetworkRevision::run($cluster, $user);
        }

        return true;
    }
}

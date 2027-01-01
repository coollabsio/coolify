<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Enums\NodeWorkloadAction;
use App\Http\Controllers\Web\Resource\ClusterResourceLive;
use App\Models\Node;
use App\Support\NodeWorkloadRows;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;

/**
 * The "Applications" page of a cluster server (the `workloads` section of Livewire\Node\Show).
 */
class NodeWorkloadsPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.workloads';
    }

    public static function component(): string
    {
        return 'Node/Applications';
    }

    public function props(Node $node, Request $request): array
    {
        $canUpdate = $request->user()->can('update', $node);

        return [
            'workloads' => fn () => array_map(fn (array $row): array => self::row($row, $canUpdate), NodeWorkloadRows::for($node)),
            'actionUrl' => route('node.workloads.actions', ['node_uuid' => $node->uuid, 'action' => '__action__'], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::post('/actions/applications/{action}', [self::class, 'action'])
            ->whereIn('action', ['deploy', 'manage', 'dns-name', 'move'])
            ->name('node.workloads.actions');
    }

    /** deployRevision(), manageWorkload(), saveWorkloadDnsName(), and moveWorkload() of Livewire\Node\Show. */
    public function action(Request $request, string $node_uuid, string $action): JsonResponse
    {
        $actions = $this->actions($request, $this->findNode($request, $node_uuid));
        $input = $request->validate([
            'revision' => ['string', 'max:255', Rule::requiredIf($action === 'deploy')],
            'workload' => ['string', 'max:255', Rule::requiredIf($action !== 'deploy')],
            'operation' => [Rule::requiredIf($action === 'manage'), Rule::enum(NodeWorkloadAction::class)],
            'name' => ['nullable', 'string'],
            'target' => ['nullable', 'string'],
        ]);
        if ($action !== 'move') {
            return $this->answer(fn (): array => match ($action) {
                'deploy' => $actions->deployRevision($input['revision']),
                'manage' => $actions->manageWorkload(NodeWorkloadAction::from($input['operation']), $input['workload']),
                'dns-name' => $actions->saveWorkloadDnsName($input['workload'], (string) ($input['name'] ?? '')),
            }, fieldErrors: $action === 'dns-name');
        }

        $deployment = null;
        $response = $this->answer(function () use ($actions, $input, &$deployment): array {
            $move = $actions->moveWorkload($input['workload'], $input['target'] ?? null);
            $deployment = $move['deployment'];

            return $move['toast'];
        }, fieldErrors: true);

        // Livewire opens the log of the move instead of the toast.
        return $deployment === null ? $response : response()->json([
            'succeeded' => true,
            'redirect' => route('project.cluster-application.deployment.show', $deployment, absolute: false),
        ]);
    }

    /**
     * @param  array<string, mixed>  $row  A row of NodeWorkloadRows::for().
     * @return array<string, mixed>
     */
    private static function row(array $row, bool $canUpdate): array
    {
        $workload = $row['workload'];

        return [
            'uuid' => $workload->uuid,
            'name' => $workload->name,
            'kind' => $workload->kindLabel(),
            'links' => ClusterResourceLive::workloadLinks($workload, $row['domainCertificates']),
            ...Arr::only($row, ['href', 'status', 'statusType', 'lastActivity']),
            'actions' => ! $canUpdate || $row['revision'] === null ? null : [
                'revision' => $row['revision']->uuid,
                'isRunning' => $row['isRunning'],
                'containerPresent' => $row['containerPresent'],
                'dnsName' => $workload->internal_dns_name ?? '',
                'moveTargets' => $row['moveTargetOptions'],
            ],
        ];
    }
}

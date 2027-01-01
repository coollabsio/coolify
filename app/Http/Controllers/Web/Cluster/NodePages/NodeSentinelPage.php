<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Models\Node;
use App\Models\User;
use App\Support\NodeSentinelStatus;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Route;

/**
 * The "Sentinel" page of a cluster server (the `sentinel` section of Livewire\Node\Show).
 */
class NodeSentinelPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.sentinel';
    }

    public static function component(): string
    {
        return 'Node/Sentinel';
    }

    public function props(Node $node, Request $request): array
    {
        return [
            'sentinel' => fn () => $this->sentinel($node, $request->user()),
            // The connection polls after an action that makes Sentinel reconnect.
            'connectionPolls' => NodeSentinelStatus::CONNECTION_POLLS,
            'actionUrl' => route('node.sentinel.actions', ['node_uuid' => $node->uuid, 'action' => '__action__'], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::post('/actions/sentinel/{action}', [self::class, 'action'])
            ->whereIn('action', ['test', 'upgrade', 'restart', 'install', 'repair-trust', 'rotate-token', 'renew-certificate'])
            ->name('node.sentinel.actions');
    }

    /** The Sentinel methods of Livewire\Node\Show. */
    public function action(Request $request, string $node_uuid, string $action): JsonResponse
    {
        $actions = $this->actions($request, $this->findNode($request, $node_uuid));

        return $this->answer(fn (): array => match ($action) {
            'test' => $actions->testFluxConnection(),
            'upgrade' => $actions->upgradeSentinel(),
            'restart' => $actions->restartSentinel(),
            'install' => $actions->installSentinel(),
            'repair-trust' => $actions->repairFluxTrust(),
            'rotate-token' => $actions->rotateSentinelToken(),
            'renew-certificate' => $actions->renewFluxCertificate(),
        });
    }

    /** @return array<string, mixed> */
    private function sentinel(Node $node, User $user): array
    {
        ['connection' => $connection, 'release' => $release, 'upgrade' => $upgrade] = NodeSentinelStatus::read($node);
        $status = NodeSentinelStatus::describe($node, $connection, $release, $upgrade);

        return [
            ...Arr::except($status, ['upgradeStatusType', 'reconnectTimeout']),
            // The actions, the last upgrade, and the troubleshooting section are only for a user who manages Sentinel.
            'management' => ! $user->can('manageSentinel', $node) ? null : [
                'reconnectTimeout' => $status['reconnectTimeout'],
                'lastUpgrade' => $upgrade === null ? null : [
                    'version' => $upgrade['version'] ?? 'unknown',
                    'status' => $status['upgradeStatusLabel'],
                    'type' => $status['upgradeStatusType'],
                    'error' => $upgrade['error'] ?: null,
                ],
                'coolifyEndpoint' => $node->sentinel_url ?: 'Not set',
                'controlEndpoint' => data_get($connection, 'endpoint') ?? 'Not connected',
                'trustBundle' => $node->flux_trust_bundle_version ?? 'Unknown',
                'trustBundleError' => $node->flux_trust_bundle_error ?: null,
                'certificate' => $user->can('update', instanceSettings()) ? $this->certificate() : null,
            ],
        ];
    }

    /** @return array{expiresAt: ?string, expiresOn: ?string, expiresIn: ?string, renewBeforeDays: int, trustUrl: string} */
    private function certificate(): array
    {
        $validUntil = NodeSentinelStatus::fluxCertificateValidUntil();

        return [
            'expiresAt' => $validUntil?->toIso8601String(),
            'expiresOn' => $validUntil?->toFormattedDateString(),
            'expiresIn' => $validUntil?->diffForHumans(),
            'renewBeforeDays' => (int) config('constants.flux.renew_before_days'),
            'trustUrl' => route('settings.node-trust', absolute: false),
        ];
    }
}

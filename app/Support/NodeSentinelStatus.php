<?php

namespace App\Support;

use App\Actions\Node\FetchLatestSentinelRelease;
use App\Actions\Node\UpgradeSentinel;
use App\Models\FluxCertificate;
use App\Models\Node;
use Carbon\CarbonImmutable;
use Carbon\CarbonInterval;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Throwable;

/**
 * The state of the "Sentinel" page of a cluster server, for Livewire\Node\Show and
 * Web\Cluster\NodePages\NodeSentinelPage.
 */
final class NodeSentinelStatus
{
    /** With a poll every 3 seconds, the page follows a Sentinel reconnect for 30 seconds. */
    public const CONNECTION_POLLS = 10;

    /**
     * What a poll or an action reads again.
     *
     * @return array{connection: array<string, mixed>|null, release: array{version: string, digest: string, image: string}|null, upgrade: array{uuid: string, status: string, version: ?string, error: ?string, updated_at: ?string}|null}
     */
    public static function read(Node $node): array
    {
        $operation = $node->operations()
            ->where('command_type', UpgradeSentinel::COMMAND_TYPE)
            ->latest('id')
            ->first();

        return [
            'connection' => Cache::get($node->cacheKey()),
            'release' => FetchLatestSentinelRelease::run(),
            'upgrade' => $operation === null ? null : [
                'uuid' => $operation->uuid,
                'status' => $operation->status->value,
                'version' => data_get($operation->request, 'version'),
                'error' => $operation->error,
                'updated_at' => $operation->updated_at?->toIso8601String(),
            ],
        ];
    }

    /**
     * The texts and flags of the page, from read().
     *
     * @param  array<string, mixed>|null  $connection
     * @param  array{version: string, digest: string, image: string}|null  $release
     * @param  array{uuid: string, status: string, version: ?string, error: ?string, updated_at: ?string}|null  $upgrade
     * @return array{isConnected: bool, lastHeartbeat: ?string, details: array<string, string>, installedVersion: ?string, latestVersion: ?string, upgradeAvailable: bool, upgradeActive: bool, upgradeStatusLabel: ?string, upgradeStatusType: string, reconnectTimeout: string}
     */
    public static function describe(Node $node, ?array $connection, ?array $release, ?array $upgrade): array
    {
        $lastHeartbeat = data_get($connection, 'last_heartbeat_at');
        try {
            $lastHeartbeatLabel = is_string($lastHeartbeat) ? Carbon::parse($lastHeartbeat)->diffForHumans() : null;
        } catch (Throwable) {
            $lastHeartbeatLabel = $lastHeartbeat;
        }
        $installedVersion = $node->runningSentinelVersion();
        $upgradeStatus = data_get($upgrade, 'status');

        return [
            'isConnected' => data_get($connection, 'status') === 'connected',
            'lastHeartbeat' => is_string($lastHeartbeat) ? $lastHeartbeat : null,
            'details' => [
                'Last heartbeat' => $lastHeartbeatLabel ?? 'Waiting for heartbeat',
                'Transport' => $connection ? strtoupper((string) data_get($connection, 'transport', 'unknown')) : 'Not connected',
                'Running version' => FetchLatestSentinelRelease::label($installedVersion, $node->installedSentinelImage()) ?? 'Unknown',
            ],
            'installedVersion' => $installedVersion,
            'latestVersion' => FetchLatestSentinelRelease::label(data_get($release, 'version'), data_get($release, 'image')),
            'upgradeAvailable' => $node->needsSentinelUpgrade($release),
            'upgradeActive' => in_array($upgradeStatus, ['queued', 'dispatched', 'running', 'verifying', 'uncertain'], true),
            'upgradeStatusLabel' => match ($upgradeStatus) {
                'queued', 'dispatched' => 'Queued',
                'running' => 'Installing',
                'verifying' => 'Waiting for reconnect',
                'succeeded' => 'Succeeded',
                'failed', 'timed_out' => 'Failed',
                'cancelled' => 'Cancelled',
                'uncertain' => 'Uncertain',
                default => null,
            },
            'upgradeStatusType' => match ($upgradeStatus) {
                'succeeded' => 'success',
                'failed', 'timed_out' => 'error',
                'cancelled' => 'neutral',
                default => 'warning',
            },
            'reconnectTimeout' => CarbonInterval::seconds(UpgradeSentinel::reconnectTimeoutSeconds())->cascade()->forHumans(),
        ];
    }

    /** The expiry of the instance-wide Flux certificate. Read it only for instance admins. */
    public static function fluxCertificateValidUntil(): ?CarbonImmutable
    {
        return FluxCertificate::query()->where('state', 'active')->value('valid_until');
    }
}

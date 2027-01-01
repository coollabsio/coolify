<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Collection as SupportCollection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The rows of the server list: status, patch badges, and resource count of each server. The Livewire server list
 * (Livewire\Server\Index) and its Svelte version (Web\ServerController::index()) use this action. The caller
 * passes only servers that the user may see.
 */
class BuildServerListRows
{
    use AsAction;

    /**
     * @param  Collection<int, Server>  $servers
     * @return SupportCollection<int, array{uuid: string, name: string, description: string|null, href: string, patchesHref: string, status: string, statusType: string, resourceCount: int, patchStatus: array{failed: bool, updates: int, security: int, rebootRequired: bool}|null, patchBadges: list<array{label: string, type: string}>, rebooting: bool, patchCheckedAt: string|null}>
     */
    public function handle(Collection $servers, bool $absoluteUrls = true): SupportCollection
    {
        $resourceCounts = Server::definedResourceCounts($servers);

        return $servers->map(function (Server $server) use ($resourceCounts, $absoluteUrls): array {
            $isTransferredAway = $server->isTransferredAway();
            $isReady = $server->settings->is_reachable
                && $server->settings->is_usable
                && ! $server->settings->force_disabled
                && ! $isTransferredAway;
            $proxyNeedsAttention = $isReady && $server->proxySet()
                && ($server->proxy->status !== 'running' || $server->hasCurrentTraefikOutdatedInfo());
            $sentinelNeedsAttention = $isReady && $server->isSentinelEnabled() && $server->sentinelStatus() === 'out_of_sync';

            $status = match (true) {
                $isTransferredAway => 'Transferred away',
                $server->settings->force_disabled => 'Disabled',
                $proxyNeedsAttention || $sentinelNeedsAttention => 'Attention required',
                $isReady => 'Operational',
                default => 'Validation required',
            };

            $statusType = match (true) {
                $proxyNeedsAttention || $sentinelNeedsAttention => 'warning',
                $isReady => 'success',
                default => 'error',
            };

            $patchStatus = auth()->user()?->can('viewSecurity', $server) ? $server->settings->patchStatus() : null;
            $rebooting = $patchStatus !== null && RebootServer::isRebooting($server);
            $patchBadges = [];
            if ($patchStatus !== null) {
                $patchBadges[] = match (true) {
                    $patchStatus['error'] !== null => ['label' => 'Patch check failed', 'type' => 'error'],
                    $patchStatus['security'] > 0 => ['label' => $patchStatus['security'].' security '.str('update')->plural($patchStatus['security']), 'type' => 'error'],
                    $patchStatus['updates'] > 0 => ['label' => $patchStatus['updates'].' '.str('update')->plural($patchStatus['updates']), 'type' => 'warning'],
                    default => ['label' => 'Up to date', 'type' => 'success'],
                };
                if ($rebooting) {
                    $patchBadges[] = ['label' => 'Rebooting…', 'type' => 'warning'];
                } elseif ($patchStatus['error'] === null && $patchStatus['reboot_required']) {
                    $patchBadges[] = ['label' => 'Reboot required', 'type' => 'warning'];
                }
            }

            return [
                'uuid' => $server->uuid,
                'name' => $server->name,
                'description' => $server->description,
                'href' => route('server.show', ['server_uuid' => $server->uuid], $absoluteUrls),
                'patchesHref' => route('server.security.patches', ['server_uuid' => $server->uuid], $absoluteUrls),
                'status' => $status,
                'statusType' => $statusType,
                'resourceCount' => $resourceCounts[$server->id] ?? 0,
                'patchStatus' => $patchStatus === null ? null : [
                    'failed' => $patchStatus['error'] !== null,
                    'updates' => $patchStatus['error'] === null ? $patchStatus['updates'] : 0,
                    'security' => $patchStatus['error'] === null ? $patchStatus['security'] : 0,
                    'rebootRequired' => $patchStatus['error'] === null && $patchStatus['reboot_required'],
                ],
                'patchBadges' => $patchBadges,
                'rebooting' => $rebooting,
                'patchCheckedAt' => $patchStatus === null ? null : 'Patches checked '.$patchStatus['checked_at']->diffForHumans(),
            ];
        })->values();
    }
}

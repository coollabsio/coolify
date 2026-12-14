<?php

namespace App\Services\Dashboard\Checks;

use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProvider;
use App\Services\Dashboard\ServerUsage;
use Illuminate\Support\Collection;

/**
 * The servers of the team that Coolify cannot connect to, whose disk is almost full, or whose CPU or memory was busy
 * for the last hour. Reads only the settings and the last Sentinel report (ServerUsage), never SSH. Only for users with access to the whole team,
 * like the Metrics page.
 */
final class UsageCheck implements CheckProvider
{
    public function key(): string
    {
        return 'usage';
    }

    public function label(): string
    {
        return 'Usage';
    }

    public function route(): string
    {
        return 'usage';
    }

    public function visibleTo(User $user, Team $team): bool
    {
        return app(AccessResolver::class)->coversWholeTeam($user, $team->id);
    }

    public function attention(Team $team): Collection
    {
        return Server::query()->where('team_id', $team->id)->with('settings')->orderBy('name')->get()
            ->reject(fn (Server $server): bool => $server->isTransferredAway())
            ->flatMap(fn (Server $server): array => $this->serverItems($server))
            ->values();
    }

    /**
     * The attention items of one server. The Usage tab filters its servers with them and passes the disk percent and
     * host usage that it read in the summary or over SSH. A null value uses the last Sentinel report.
     *
     * @param  ?array{cpuAvg: ?float, cpuMax: ?float, memAvg: ?float, memMax: ?float}  $hostUsage
     * @return array<int, AttentionItem>
     */
    public function serverItems(Server $server, ?float $diskPercent = null, ?array $hostUsage = null): array
    {
        $state = ServerUsage::state($server);
        if (! $state['connected']) {
            return array_filter([$this->connectionItem($server, $state)]);
        }

        return array_values(array_filter([
            $this->diskItem($server, $diskPercent),
            ...$this->busyItems($server, $hostUsage ?? ServerUsage::hostUsage($server)),
        ]));
    }

    /**
     * A disabled server or one without an IP is intended, so only a lost connection is reported.
     * The cached disk and CPU values of a server that is not connected are old, so they are not reported.
     *
     * @param  array{label: string, type: string, connected: bool}  $state
     */
    private function connectionItem(Server $server, array $state): ?AttentionItem
    {
        if (! in_array($state['label'], ['Unreachable', 'Not ready'], true)) {
            return null;
        }

        return new AttentionItem(
            key: 'usage-connection-'.$server->uuid,
            urgency: $state['type'] === 'error' ? 0 : 1,
            badgeType: $state['type'],
            badgeLabel: $state['label'],
            title: $state['label'] === 'Unreachable' ? 'Coolify cannot connect to the server' : 'Docker is not ready on the server',
            subtitle: $server->name,
            url: route('server.show', ['server_uuid' => $server->uuid]),
            actionLabel: 'Open',
            icon: 'servers',
        );
    }

    /**
     * From the given disk percent, else only from a fresh report, like the CPU and memory items, so an old value
     * does not show as current.
     */
    private function diskItem(Server $server, ?float $percent): ?AttentionItem
    {
        if ($percent === null) {
            $disk = ServerUsage::disk($server);
            $fresh = $disk !== null && ! $disk['at']->isBefore(now()->subSeconds($server->waitBeforeDoingSshCheck()));
            $percent = $fresh ? $disk['percent'] : null;
        }
        $threshold = ServerUsage::diskThreshold($server);
        if ($percent === null || $percent < $threshold) {
            return null;
        }

        return new AttentionItem(
            key: 'usage-disk-'.$server->uuid,
            urgency: 1,
            badgeType: $percent >= 95 ? 'error' : 'warning',
            badgeLabel: 'Disk full',
            title: 'Disk is '.round($percent).'% full',
            subtitle: $server->name.' · alert at '.$threshold.'%',
            url: route('server.docker-cleanup', ['server_uuid' => $server->uuid]),
            actionLabel: 'Clean up',
            icon: 'servers',
        );
    }

    /**
     * CPU or memory whose average over the last hour is at 90% or more. Only from a fresh report with samples.
     *
     * @param  ?array{cpuAvg: ?float, cpuMax: ?float, memAvg: ?float, memMax: ?float}  $usage
     * @return array<int, AttentionItem>
     */
    private function busyItems(Server $server, ?array $usage): array
    {
        if ($usage === null) {
            return [];
        }

        $items = [];
        foreach ([
            'cpu' => ['avg' => $usage['cpuAvg'], 'max' => $usage['cpuMax'], 'badge' => 'CPU busy', 'title' => 'CPU busy for the last hour'],
            'memory' => ['avg' => $usage['memAvg'], 'max' => $usage['memMax'], 'badge' => 'Memory full', 'title' => 'Memory almost full for the last hour'],
        ] as $resource => $values) {
            if ($values['avg'] === null || $values['avg'] < 90) {
                continue;
            }

            $peak = $values['max'] === null ? '' : ' · peak '.round($values['max']).'%';
            $items[] = new AttentionItem(
                key: "usage-{$resource}-{$server->uuid}",
                urgency: 1,
                badgeType: 'warning',
                badgeLabel: $values['badge'],
                title: $values['title'],
                subtitle: $server->name.' · avg '.round($values['avg']).'%'.$peak,
                url: route('metrics', ['server' => $server->uuid]),
                actionLabel: 'Metrics',
                icon: 'servers',
            );
        }

        return $items;
    }
}

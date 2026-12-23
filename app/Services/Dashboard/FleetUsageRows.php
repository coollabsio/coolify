<?php

namespace App\Services\Dashboard;

use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Dashboard\Checks\UsageCheck;
use App\Services\SentinelMetricsClient;
use Illuminate\Support\Collection;

/**
 * The rows of the Usage tab of the dashboard for both UIs (Livewire\Fleet\Usage and Web\Fleet\UsageController): the
 * CPU of each server of the session team over the last hour, and its memory, disk, and load. rows() reads only the
 * database and the last Sentinel report (ServerUsage). readLive() reads over SSH only the servers whose Sentinel does
 * not send `host_usage` or its summary in the report, one SSH command per server, all servers at once.
 */
final class FleetUsageRows
{
    /** The filter options: a server that Coolify cannot use, one with an alert of the Overview, or neither. */
    public const STATUSES = [
        'needs_attention' => 'Needs attention',
        'unreachable' => 'Unreachable',
        'healthy' => 'Healthy',
    ];

    /** A user who lost access to the whole team, or has no session team, sees no servers. */
    public static function authorize(?User $user, ?Team $team): void
    {
        abort_unless($user !== null && $team !== null && app(AccessResolver::class)->coversWholeTeam($user, $team->id), 403);
    }

    /**
     * The known status keys of a request value, once each. A malformed value gives no filter.
     *
     * @return list<string>
     */
    public static function statuses(mixed $statuses): array
    {
        return array_values(array_unique(array_intersect(
            array_filter(is_array($statuses) ? $statuses : [], 'is_string'),
            array_keys(self::STATUSES),
        )));
    }

    /**
     * Values read over SSH, keyed by server UUID, with the Unix time of the read. A value is null when its read failed.
     *
     * @return array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>, at: int}>
     */
    public static function readLive(): array
    {
        $clients = [];
        foreach (self::servers() as $server) {
            if (self::readsMetrics($server) && (ServerUsage::summary($server) === null || ServerUsage::hostUsage($server) === null)) {
                $client = self::attempt(function () use ($server): SentinelMetricsClient {
                    $server->settings->ensureValidSentinelToken();

                    return app(SentinelMetricsClient::class, ['server' => $server]);
                });
                if ($client !== null) {
                    $clients[$server->uuid] = $client;
                }
            }
        }
        self::attempt(fn () => SentinelMetricsClient::prefetchUsage($clients));

        $at = now()->getTimestamp();

        return collect($clients)
            ->map(fn (SentinelMetricsClient $client): array => [
                'summary' => self::attempt(fn () => $client->summary()),
                'hostUsage' => self::attempt(fn () => $client->hostUsage()),
                'at' => $at,
            ])
            ->all();
    }

    /**
     * The rows of the servers of the session team, filtered by the search (name or IP) and the statuses, and the
     * number of servers of each status within the search.
     *
     * @param  list<string>  $statuses  Keys of self::STATUSES.
     * @param  array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>, at: int}>  $live  The result of readLive().
     * @return array{statusCounts: Collection<string, int>, hasServers: bool, rows: Collection<int, array<string, mixed>>}
     */
    public static function rows(User $user, string $search, array $statuses, array $live, bool $liveLoaded): array
    {
        $check = app(UsageCheck::class);
        $search = mb_strtolower(trim($search));
        $rows = self::servers()->map(fn (Server $server): array => self::row($server, $user, $check, $live, $liveLoaded));
        $inSearch = $rows->filter(fn (array $row): bool => $search === ''
            || str_contains(mb_strtolower($row['server']->name), $search)
            || str_contains(mb_strtolower((string) $row['server']->ip), $search));
        $shown = $statuses === []
            ? $inSearch
            : $inSearch->filter(fn (array $row): bool => in_array($row['status'], $statuses, true));

        return [
            'statusCounts' => $inSearch->countBy('status'),
            'hasServers' => $rows->isNotEmpty(),
            'rows' => $shown->values(),
        ];
    }

    /**
     * The values of one server row. The status uses the disk, CPU, and memory values that the row shows,
     * except a disk value of an old report, which the row shows with its age.
     *
     * @param  array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>, at: int}>  $live
     * @return array<string, mixed>
     */
    private static function row(Server $server, User $user, UsageCheck $check, array $live, bool $liveLoaded): array
    {
        $state = ServerUsage::state($server);
        $metrics = self::readsMetrics($server);
        $pushedSummary = $metrics ? ServerUsage::summary($server) : null;
        $pushedHostUsage = $metrics ? ServerUsage::hostUsage($server) : null;
        $summary = $pushedSummary ?? $live[$server->uuid]['summary'] ?? null;
        $hostUsage = $pushedHostUsage ?? $live[$server->uuid]['hostUsage'] ?? null;
        $liveDisk = $summary['diskPercent'] ?? null;
        $stored = ServerUsage::disk($server);
        $diskPercent = $liveDisk ?? $stored['percent'] ?? null;
        $source = fn (?array $pushed, ?array $read): ?string => match (true) {
            $pushed !== null => 'Reported by Sentinel '.$pushed['at']->diffForHumans(),
            $read !== null => 'Read now',
            default => null,
        };

        return [
            'server' => $server,
            'status' => match (true) {
                ! $state['connected'] => 'unreachable',
                $check->serverItems($server, $liveDisk, $hostUsage) !== [] => 'needs_attention',
                default => 'healthy',
            },
            'state' => $state,
            'threshold' => ServerUsage::diskThreshold($server),
            'metrics' => $metrics,
            'canEnableMetrics' => ! $server->isMetricsEnabled() && $server->isSentinelEnabled() && $user->can('update', $server),
            'summary' => $summary,
            'hostUsage' => $hostUsage,
            // Before the live read finishes, a value that is not stored yet is still loading.
            'pending' => $metrics && ! $liveLoaded,
            'summarySource' => $source($pushedSummary, $summary),
            'hostUsageSource' => $source($pushedHostUsage, $hostUsage),
            'diskPercent' => $diskPercent,
            // Only the disk value of an older report is older than the page.
            'diskAt' => $liveDisk === null ? ($stored['at'] ?? null) : null,
        ];
    }

    /**
     * @return Collection<int, Server>
     */
    private static function servers(): Collection
    {
        return Server::ownedByCurrentTeam()->get()
            ->reject(fn (Server $server): bool => $server->isTransferredAway())
            ->values();
    }

    /** Coolify reads Sentinel only on a server it can connect to, like the Metrics page. */
    private static function readsMetrics(Server $server): bool
    {
        return $server->isMetricsEnabled() && $server->isSentinelEnabled() && ServerUsage::state($server)['connected'];
    }

    /** One failing server must not fail the page. */
    private static function attempt(\Closure $read): mixed
    {
        try {
            return $read();
        } catch (\Throwable) {
            return null;
        }
    }
}

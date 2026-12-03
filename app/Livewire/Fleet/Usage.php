<?php

namespace App\Livewire\Fleet;

use App\Models\Server;
use App\Services\Access\AccessResolver;
use App\Services\Dashboard\Checks\UsageCheck;
use App\Services\Dashboard\ServerUsage;
use App\Services\SentinelMetricsClient;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;
use Livewire\Component;

/**
 * The Usage tab of the dashboard: the CPU of each server of the session team over the last hour, and its memory, disk,
 * and load. The first render reads only the database and the last Sentinel report (ServerUsage). loadLive() then
 * reads over SSH only the servers whose Sentinel does not send `host_usage` or its summary in the report, one SSH
 * command per server, all servers at once. Live values are on the Metrics page.
 */
class Usage extends Component
{
    /** The filter options: a server that Coolify cannot use, one with an alert of the Overview, or neither. */
    public const STATUSES = [
        'needs_attention' => 'Needs attention',
        'unreachable' => 'Unreachable',
        'healthy' => 'Healthy',
    ];

    #[Url(except: '')]
    public string $search = '';

    /**
     * Untyped, like in Backups: a malformed URL or request value must not fail the page.
     *
     * @var list<string> Keys of self::STATUSES.
     */
    #[Url(except: [])]
    public $statuses = [];

    /**
     * Values read over SSH, keyed by server UUID. A value is null when its read failed.
     *
     * @var array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>}>
     */
    #[Locked]
    public array $live = [];

    #[Locked]
    public bool $liveLoaded = false;

    /** Runs on every request, so a user who lost access to the whole team, or switched teams, sees no servers. */
    public function boot(): void
    {
        abort_unless(app(AccessResolver::class)->coversWholeTeam(auth()->user(), currentTeam()->id), 403);
    }

    public function updated(): void
    {
        $this->statuses = array_values(array_intersect(
            array_filter(is_array($this->statuses) ? $this->statuses : [], 'is_string'),
            array_keys(self::STATUSES),
        ));
    }

    public function toggleStatus(string $status): void
    {
        if (! array_key_exists($status, self::STATUSES)) {
            return;
        }

        $this->statuses = in_array($status, $this->statuses, true)
            ? array_values(array_diff($this->statuses, [$status]))
            : [...$this->statuses, $status];
    }

    public function resetFilters(): void
    {
        $this->statuses = [];
    }

    public function loadLive(): void
    {
        $clients = [];
        foreach ($this->servers() as $server) {
            if ($this->readsMetrics($server) && (ServerUsage::summary($server) === null || ServerUsage::hostUsage($server) === null)) {
                $client = $this->attempt(function () use ($server): SentinelMetricsClient {
                    $server->settings->ensureValidSentinelToken();

                    return app(SentinelMetricsClient::class, ['server' => $server]);
                });
                if ($client !== null) {
                    $clients[$server->uuid] = $client;
                }
            }
        }
        $this->attempt(fn () => SentinelMetricsClient::prefetchUsage($clients));

        $this->live = collect($clients)
            ->map(fn (SentinelMetricsClient $client): array => [
                'summary' => $this->attempt(fn () => $client->summary()),
                'hostUsage' => $this->attempt(fn () => $client->hostUsage()),
            ])
            ->all();
        $this->liveLoaded = true;
    }

    public function render(): View
    {
        $this->updated();
        $user = auth()->user();
        $check = app(UsageCheck::class);
        $search = mb_strtolower(trim($this->search));
        $servers = $this->servers()->map(fn (Server $server): array => [
            'server' => $server,
            'status' => match (true) {
                ! ServerUsage::state($server)['connected'] => 'unreachable',
                $check->serverItems($server) !== [] => 'needs_attention',
                default => 'healthy',
            },
        ]);
        $inSearch = $servers->filter(fn (array $entry): bool => $search === ''
            || str_contains(mb_strtolower($entry['server']->name), $search)
            || str_contains(mb_strtolower((string) $entry['server']->ip), $search));
        $shown = $this->statuses === []
            ? $inSearch
            : $inSearch->filter(fn (array $entry): bool => in_array($entry['status'], $this->statuses, true));

        return view('livewire.fleet.usage', [
            'statusCounts' => $inSearch->countBy('status'),
            'hasServers' => $servers->isNotEmpty(),
            'rows' => $shown->values()->map(function (array $entry) use ($user): array {
                $server = $entry['server'];
                $metrics = $this->readsMetrics($server);
                $pushedSummary = $metrics ? ServerUsage::summary($server) : null;
                $pushedHostUsage = $metrics ? ServerUsage::hostUsage($server) : null;
                $summary = $pushedSummary ?? $this->live[$server->uuid]['summary'] ?? null;
                $hostUsage = $pushedHostUsage ?? $this->live[$server->uuid]['hostUsage'] ?? null;
                $liveDisk = $summary['diskPercent'] ?? null;
                $stored = ServerUsage::disk($server);
                $source = fn (?array $pushed, ?array $read): ?string => match (true) {
                    $pushed !== null => 'Reported by Sentinel '.$pushed['at']->diffForHumans(),
                    $read !== null => 'Read now',
                    default => null,
                };

                return [
                    'server' => $server,
                    'state' => ServerUsage::state($server),
                    'threshold' => ServerUsage::diskThreshold($server),
                    'metrics' => $metrics,
                    'canEnableMetrics' => ! $server->isMetricsEnabled() && $server->isSentinelEnabled() && $user->can('update', $server),
                    'summary' => $summary,
                    'hostUsage' => $hostUsage,
                    // Before loadLive() finishes, a value that is not stored yet is still loading.
                    'pending' => $metrics && ! $this->liveLoaded,
                    'summarySource' => $source($pushedSummary, $summary),
                    'hostUsageSource' => $source($pushedHostUsage, $hostUsage),
                    'diskPercent' => $liveDisk ?? $stored['percent'] ?? null,
                    // Only the disk value of an older report is older than the page.
                    'diskAt' => $liveDisk === null ? ($stored['at'] ?? null) : null,
                ];
            }),
        ]);
    }

    /**
     * @return Collection<int, Server>
     */
    private function servers(): Collection
    {
        return Server::ownedByCurrentTeam()->get()
            ->reject(fn (Server $server): bool => $server->isTransferredAway())
            ->values();
    }

    /** Coolify reads Sentinel only on a server it can connect to, like the Metrics page. */
    private function readsMetrics(Server $server): bool
    {
        return $server->isMetricsEnabled() && $server->isSentinelEnabled() && ServerUsage::state($server)['connected'];
    }

    /** One failing server must not fail the page. */
    private function attempt(\Closure $read): mixed
    {
        try {
            return $read();
        } catch (\Throwable) {
            return null;
        }
    }
}

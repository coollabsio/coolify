<?php

namespace App\Services\Dashboard;

use App\Models\Server;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;

/**
 * The usage data of a server that the dashboard can read without SSH: the root disk usage, the summary, and the CPU
 * and memory usage of the last hour of the last Sentinel report, and the connection state from the server settings.
 */
final class ServerUsage
{
    private const DISK_TTL_SECONDS = 86400;

    /** Called on every Sentinel push. A missing value (no push for a day) shows as unknown. */
    public static function rememberDisk(Server $server, int|float|string $percent): void
    {
        if (! is_numeric($percent)) {
            return;
        }

        self::store(self::diskKey($server), ['percent' => (float) $percent], self::DISK_TTL_SECONDS);
    }

    /**
     * @return ?array{percent: float, at: Carbon}
     */
    public static function disk(Server $server): ?array
    {
        $stored = self::read(self::diskKey($server));
        if (! is_array($stored) || ! isset($stored['percent'], $stored['at'])) {
            return null;
        }

        return ['percent' => (float) $stored['percent'], 'at' => Carbon::createFromTimestamp($stored['at'])];
    }

    /**
     * Called on every report of a Sentinel that sends its summary.
     *
     * @param  array<string, mixed>  $parsed  The result of SentinelMetricsClient::parseSummary().
     */
    public static function rememberSummary(Server $server, array $parsed): void
    {
        self::store(self::summaryKey($server), ['summary' => $parsed], $server->waitBeforeDoingSshCheck());
    }

    /**
     * The summary of the last report, or null when no report sent one within the time after which Coolify stops
     * trusting Sentinel (Server::waitBeforeDoingSshCheck()).
     *
     * @return ?array{cpu: ?float, memUsed: ?int, memTotal: ?int, diskPercent: ?float, load1: ?float, load15: ?float, at: Carbon}
     */
    public static function summary(Server $server): ?array
    {
        $summary = self::fresh($server, self::summaryKey($server));

        // Summaries stored before load15 was parsed have no such key.
        return $summary === null ? null : ['load15' => null, ...$summary];
    }

    /**
     * Called on every report of a Sentinel that sends `host_usage`.
     *
     * @param  array<string, mixed>  $parsed  The result of SentinelMetricsClient::parseHostUsage().
     */
    public static function rememberHostUsage(Server $server, array $parsed): void
    {
        self::store(self::hostUsageKey($server), ['summary' => $parsed], $server->waitBeforeDoingSshCheck());
    }

    /**
     * The CPU and memory usage of the last hour from the last report, with the same freshness rule as summary().
     *
     * @return ?array{windowSeconds: ?int, cpuCount: ?int, cpuAvg: ?float, cpuMax: ?float, memAvg: ?float, memMax: ?float, at: Carbon}
     */
    public static function hostUsage(Server $server): ?array
    {
        return self::fresh($server, self::hostUsageKey($server));
    }

    /**
     * The cache entry lives as long as the freshness window of the server at write time. The read-time check still
     * applies, so a later shorter push interval expires the entry earlier.
     *
     * @return ?array<string, mixed>
     */
    private static function fresh(Server $server, string $key): ?array
    {
        $stored = self::read($key);
        if (! is_array($stored) || ! is_array($stored['summary'] ?? null) || ! isset($stored['at'])) {
            return null;
        }

        $at = Carbon::createFromTimestamp($stored['at']);
        if ($at->isBefore(now()->subSeconds($server->waitBeforeDoingSshCheck()))) {
            return null;
        }

        return [...$stored['summary'], 'at' => $at];
    }

    /**
     * JSON text, because the Go backend also writes these entries and never writes serialized PHP values.
     *
     * @param  array<string, mixed>  $values
     */
    private static function store(string $key, array $values, int $seconds): void
    {
        Cache::put($key, json_encode([...$values, 'at' => now()->getTimestamp()], JSON_THROW_ON_ERROR), $seconds);
    }

    /** An older Coolify version stored the array itself. */
    private static function read(string $key): mixed
    {
        $stored = Cache::get($key);

        return is_string($stored) ? json_decode($stored, true) : $stored;
    }

    /**
     * The connection state from the settings flags, like Server::isFunctional() but without its side effects.
     *
     * @return array{label: string, type: 'success'|'warning'|'error', connected: bool}
     */
    public static function state(Server $server): array
    {
        $settings = $server->settings;

        return match (true) {
            (bool) $settings->force_disabled => ['label' => 'Disabled', 'type' => 'error', 'connected' => false],
            $server->hasPlaceholderIp() => ['label' => 'Not set up', 'type' => 'warning', 'connected' => false],
            ! $settings->is_reachable => ['label' => 'Unreachable', 'type' => 'error', 'connected' => false],
            ! $settings->is_usable => ['label' => 'Not ready', 'type' => 'warning', 'connected' => false],
            default => ['label' => 'Reachable', 'type' => 'success', 'connected' => true],
        };
    }

    public static function diskThreshold(Server $server): int
    {
        return (int) ($server->settings->server_disk_usage_notification_threshold ?? 80);
    }

    private static function summaryKey(Server $server): string
    {
        return 'server-usage-summary:'.$server->id;
    }

    private static function hostUsageKey(Server $server): string
    {
        return 'server-usage-host:'.$server->id;
    }

    private static function diskKey(Server $server): string
    {
        return 'server-usage-disk:'.$server->id;
    }
}

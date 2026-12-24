<?php

namespace App\Actions\Node;

use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Sentinel\FetchContainerLogs;
use App\Models\EnvironmentVariable;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\User;
use RuntimeException;

/**
 * The runtime logs of one replica of a cluster application, for both UIs: Livewire Project\Shared\GetLogs and
 * Sections\ClusterLogsSection (Svelte). They come from Sentinel (`container.logs.v1`), which always sends timestamps.
 */
final class ReadClusterContainerLogs
{
    /** Logs can hold secrets, so a read needs `update` on the application. */
    public static function canRead(?User $user, NodeWorkload $workload, Node $node): bool
    {
        return $node->team_id === $workload->team_id
            && $user?->can('update', $workload) === true
            && $workload->nodes()->whereKey($node->id)->exists();
    }

    /** The line count of the viewer: -1 is all lines, an empty or non-positive count is 1000. */
    public static function tail(?int $lines): int
    {
        return match (true) {
            $lines === -1 || $lines > FetchContainerLogs::MAX_LINES => FetchContainerLogs::MAX_LINES,
            $lines === null || $lines <= 0 => 1000,
            default => $lines,
        };
    }

    /**
     * The lines for the viewer. A Docker timestamp in `$since` becomes Sentinel's whole-second `since_unix_seconds`;
     * the browser drops lines it already has.
     *
     * @throws RuntimeException The logs are not available, with the reason for the user.
     */
    public static function read(Node $node, NodeWorkload $workload, int $lines, ?string $since, int $instance): string
    {
        $sinceUnixSeconds = $since !== null && preg_match(ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN, $since)
            ? strtotime(substr($since, 0, 19).'Z')
            : null;

        return self::format(
            FetchContainerLogs::run($node, $workload, $lines, $sinceUnixSeconds ?: null, $instance),
            ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES,
            timestamped: true,
        );
    }

    /**
     * The lines for a copy or a download. Always redacted.
     *
     * @throws RuntimeException The logs are not available, with the reason for the user.
     */
    public static function export(Node $node, NodeWorkload $workload, int $lines, int $maxBytes, bool $timestamped, int $instance): string
    {
        return sanitizeLogsForExport(
            self::format(FetchContainerLogs::run($node, $workload, $lines, instance: $instance), $maxBytes, $timestamped),
            EnvironmentVariable::logRedactionSecretsFor($workload),
        );
    }

    /**
     * @param  array{logs: string, truncated: bool}  $result
     */
    private static function format(array $result, int $maxBytes, bool $timestamped): string
    {
        $logs = $result['logs'];
        $outputTruncated = strlen($logs) > $maxBytes;
        $logs = removeAnsiColors($outputTruncated ? substr($logs, 0, $maxBytes) : $logs);
        if (! $timestamped) {
            $logs = (string) preg_replace('/^\d{4}-\d{2}-\d{2}T\S+ /m', '', $logs);
        }
        $logs = rtrim($logs, "\n");
        if ($result['truncated']) {
            $logs .= "\n\n[... Output truncated by Sentinel ...]";
        }
        if ($outputTruncated) {
            $logs .= "\n\n[... Output truncated at ".($maxBytes / 1024 / 1024).'MB limit ...]';
        }

        return $logs;
    }
}

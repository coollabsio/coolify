<?php

namespace App\Actions\Docker;

use App\Helpers\SshMultiplexingHelper;
use App\Models\Node;
use App\Models\Server;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Process;

/**
 * Reads the bounded `docker logs` output of one container over SSH: the runtime log viewer
 * (Livewire Project\Shared\GetLogs and the Svelte proxy logs page).
 */
class ReadContainerLogs
{
    public const MAX_LOG_LINES = 50000;

    public const MAX_DISPLAY_SIZE_BYTES = 5 * 1024 * 1024;

    public const MAX_DOWNLOAD_SIZE_BYTES = 50 * 1024 * 1024;

    public const DOCKER_TIMESTAMP_PATTERN = '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$/';

    /**
     * Run a log command (see command()): sorted by timestamp when timestamped, with a note when the output was cut.
     */
    public static function run(Server $server, string $command, int $maxBytes, string $limitLabel, bool $timestamped = true): string
    {
        $fetched = self::fetch($server, $command, $maxBytes);
        $logs = $fetched['logs'];
        if ($timestamped) {
            // Docker writes stdout and stderr separately, so sort timestamped lines back into order.
            $logs = str($logs)->split('/\n/')->sort(function ($a, $b) {
                return explode(' ', $a)[0] <=> explode(' ', $b)[0];
            })->join("\n");
        }

        if ($fetched['truncated']) {
            $logs .= "\n\n[... Output truncated at {$limitLabel} limit ...]";
        }

        return $logs;
    }

    /**
     * Exported logs are often shared, so only admins and owners of the team of the resource (or of the server, for
     * server-level containers) can export them without redaction.
     */
    public static function canExportRaw(?User $user, Model $owner): bool
    {
        $teamId = $owner instanceof Server || $owner instanceof Node ? $owner->team_id : $owner->team()?->id;

        return $teamId !== null && ($user?->isAdminOfTeam($teamId) ?? false);
    }

    /**
     * GetLogs::exportText(): copied or downloaded logs are redacted, unless "Hide secrets" is off and the user can
     * export raw logs of the owner (resource, service, or server).
     *
     * @param  array{known?: array<int, string>, locked?: array<int, string>}  $redactionSecrets
     */
    public static function exportText(?User $user, Model $owner, string $logs, bool $hideSecrets, array $redactionSecrets): string
    {
        if (! $hideSecrets && self::canExportRaw($user, $owner)) {
            return $logs;
        }

        return sanitizeLogsForExport($logs, $redactionSecrets);
    }

    public static function command(Server $server, string $container, string $options): string
    {
        $options = trim($options);
        $options = $options === '' ? '' : "{$options} ";
        $command = $server->isSwarm()
            ? "docker service logs {$options}{$container}"
            : "docker logs {$options}{$container}";
        $command = remoteCommandWithTimeout($command, 30);

        if ($server->isNonRoot()) {
            $command = parseCommandsByLineForSudo(collect($command), $server)[0];
        }

        return $command;
    }

    /**
     * @return array{logs: string, truncated: bool}
     */
    public static function fetch(Server $server, string $command, int $maxBytes): array
    {
        // bounded() caps the output at $maxBytes + 1, so one extra byte means truncation.
        $output = Process::timeout(DOCKER_LOGS_LOCAL_TIMEOUT)
            ->input(SshMultiplexingHelper::sshBatchInput(self::bounded($command, $maxBytes)))
            ->run(SshMultiplexingHelper::generateSshBatchCommand($server))
            ->output();
        $truncated = strlen($output) > $maxBytes;
        // Invalid UTF-8 from a container would make the JSON response fail, so the viewer would stay empty.
        $logs = rtrim(sanitize_utf8_text(removeAnsiColors($truncated ? substr($output, 0, $maxBytes) : $output)), "\n");

        return ['logs' => $logs, 'truncated' => $truncated];
    }

    public static function bounded(string $command, int $maxBytes): string
    {
        return "({$command}) 2>&1 | head -c ".($maxBytes + 1);
    }

    /**
     * `--since` without `-n` makes dockerd decode the complete log file of the container on each
     * stream tick, which keeps it at full CPU for large logs. With `-n`, dockerd reads from the end.
     * The viewer keeps at most MAX_LOG_LINES lines, so a stream tick never needs more.
     */
    public static function sinceOptions(string $since): string
    {
        return "--since {$since} -n ".self::MAX_LOG_LINES.' -t';
    }

    /**
     * The `-n` value for a requested line count: -1 is all lines, an empty or non-positive count is 1000,
     * and the count is at most MAX_LOG_LINES.
     */
    public static function tail(?int $numberOfLines): int|string
    {
        if ($numberOfLines === -1) {
            return 'all';
        }
        if (is_null($numberOfLines) || $numberOfLines <= 0) {
            return 1000;
        }

        return min($numberOfLines, self::MAX_LOG_LINES);
    }
}

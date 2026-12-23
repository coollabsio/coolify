<?php

namespace App\Actions\Docker;

use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * Reads every container of one service and returns one timestamp-ordered stream, each line prefixed with the label
 * of its source: the runtime logs page of a service with several containers (Livewire Project\Shared\GetLogs and
 * Web\Resource\ResourceLogsController). The caller authorizes the sources (server of the resource, safe container name).
 */
class ReadMergedContainerLogs
{
    /**
     * @param  list<array{server: Server, container: string, label: string}>  $sources
     * @param  array<string, mixed>|null  $since  The last Docker timestamp per source label (stream ticks).
     * @param  int|string  $tail  The `-n` value (ReadContainerLogs::tail()).
     */
    public static function run(array $sources, ?array $since, int|string $tail, int $maxBytes, string $limitLabel, bool $export, bool $all, bool $stripTimestamps): string
    {
        if ($sources === []) {
            return '';
        }

        $groups = [];
        $truncated = false;
        foreach ($sources as $source) {
            $sinceValue = self::dockerSince($since, $source['label']);
            if ($all) {
                $options = '-t';
            } elseif ($sinceValue !== null) {
                $options = ReadContainerLogs::sinceOptions($sinceValue);
            } else {
                $options = "-n {$tail} -t";
            }
            $fetched = ReadContainerLogs::fetch(
                $source['server'],
                ReadContainerLogs::command($source['server'], $source['container'], $options),
                $maxBytes,
            );
            $truncated = $truncated || $fetched['truncated'];
            $groups[] = ['label' => $source['label'], 'logs' => $fetched['logs']];
        }

        $merged = self::join($groups, $stripTimestamps, $export);
        if (strlen($merged) > $maxBytes) {
            $merged = rtrim(mb_strcut($merged, 0, $maxBytes, 'UTF-8'), "\n");
            $truncated = true;
        }
        if ($truncated && $merged !== '') {
            $merged .= "\n\n[... Output truncated at {$limitLabel} limit ...]";
        }

        return $merged;
    }

    /**
     * The sources of a read, checked against the resource: each server must be a server of the resource in the team of
     * the resource, each container name safe for the shell, and each label unique. Null rejects the whole read.
     * Sources on a server that is not functional are skipped. The caller checks `update` on the resource.
     *
     * @param  array<int, mixed>  $sources
     * @return list<array{server: Server, container: string, label: string}>|null
     */
    public static function authorizedSources(Model $resource, array $sources): ?array
    {
        $team = method_exists($resource, 'team') ? $resource->team() : null;
        $teamId = is_object($team) ? ($team->id ?? null) : null;
        if (! is_numeric($teamId)) {
            return null;
        }

        $allowed = self::serversForResource($resource)->keyBy(fn (Server $server): string => (string) $server->uuid);
        $resolved = [];
        $labels = [];
        foreach ($sources as $source) {
            if (! is_array($source)) {
                return null;
            }
            $uuid = (string) ($source['server'] ?? '');
            $container = (string) ($source['container'] ?? '');
            $label = (string) ($source['label'] ?? '');
            if ($label === '' || str_contains($label, "\t") || str_contains($label, "\n") || isset($labels[$label])) {
                return null;
            }
            $server = $allowed->get($uuid);
            if (! $server instanceof Server || (int) $server->team_id !== (int) $teamId) {
                return null;
            }
            if (! ValidationPatterns::isValidContainerName($container)) {
                return null;
            }
            if (! $server->isFunctional()) {
                continue;
            }
            $labels[$label] = true;
            $resolved[] = [
                'server' => $server,
                'container' => $container,
                'label' => $label,
            ];
        }

        return $resolved;
    }

    /**
     * The servers whose containers belong to the resource.
     *
     * @return Collection<int, Server>
     */
    public static function serversForResource(Model $resource): Collection
    {
        if ($resource instanceof Application) {
            return $resource->maintenanceServers();
        }
        if ($resource instanceof Service) {
            return collect([$resource->server])->filter();
        }
        if (method_exists($resource, 'destination')) {
            return collect([$resource->destination?->server])->filter();
        }

        return collect();
    }

    /**
     * @param  array<string, mixed>|null  $since
     */
    private static function dockerSince(?array $since, string $label): ?string
    {
        $value = $since[$label] ?? null;
        if (! is_string($value) || preg_match(ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN, $value) !== 1) {
            return null;
        }

        return $value;
    }

    /**
     * @param  list<array{label: string, logs: string}>  $groups
     */
    private static function join(array $groups, bool $stripTimestamp, bool $export): string
    {
        $rows = [];
        foreach ($groups as $group) {
            if ($group['logs'] === '') {
                continue;
            }
            foreach (explode("\n", $group['logs']) as $line) {
                if (trim($line) === '') {
                    continue;
                }
                $rows[] = [
                    'timestamp' => explode(' ', $line, 2)[0],
                    'label' => $group['label'],
                    'line' => $line,
                ];
            }
        }

        usort($rows, function (array $left, array $right): int {
            $byTime = $left['timestamp'] <=> $right['timestamp'];

            return $byTime !== 0 ? $byTime : strcmp($left['label'], $right['label']);
        });

        $lines = [];
        foreach ($rows as $row) {
            $text = $stripTimestamp ? self::stripDockerTimestamp($row['line']) : $row['line'];
            $lines[] = $export ? $row['label'].' | '.$text : $row['label']."\t".$text;
        }

        return implode("\n", $lines);
    }

    private static function stripDockerTimestamp(string $line): string
    {
        if (preg_match('/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z (.*)$/s', $line, $matches) === 1) {
            return $matches[1];
        }

        return $line;
    }
}

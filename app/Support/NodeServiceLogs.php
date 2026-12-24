<?php

namespace App\Support;

use App\Actions\Sentinel\FetchNodeLogs;
use App\Models\Node;
use Illuminate\Validation\Rule;
use RuntimeException;
use Throwable;

/**
 * The log events of the "Logs" page of a cluster server, for Livewire\Node\Logs and Web\Cluster\NodePages\NodeLogsPage.
 * The caller authorizes `manageSentinel` and validates the input with rules().
 */
final class NodeServiceLogs
{
    /** @var array<string, string> */
    public const LEVEL_FILTERS = [
        'all' => 'All levels',
        'warn' => 'Warnings and errors',
        'error' => 'Errors only',
    ];

    /** @var list<int> */
    public const LIMITS = [50, 100, 200, 500];

    /** @return array<string, list<mixed>> */
    public static function rules(): array
    {
        return [
            'source' => ['required', 'string', Rule::in(array_keys(FetchNodeLogs::SOURCES))],
            'limit' => ['required', 'integer', Rule::in(self::LIMITS)],
        ];
    }

    /**
     * @return array{events: list<array{timestamp_unix_ms: int, level: string, component: string, message: string, fields: array<string, string>}>, transport: string|null, truncated: bool, loadError: string|null}
     */
    public static function read(Node $node, string $source, int $limit): array
    {
        try {
            $result = FetchNodeLogs::run($node, $source, $limit);

            return ['events' => $result['events'], 'transport' => $result['transport'], 'truncated' => $result['truncated'], 'loadError' => null];
        } catch (Throwable $e) {
            return [
                'events' => [],
                'transport' => null,
                'truncated' => false,
                'loadError' => $e instanceof RuntimeException && str_starts_with($e->getMessage(), 'Flux ')
                    ? $e->getMessage()
                    : 'Could not read logs from this Node.',
            ];
        }
    }
}

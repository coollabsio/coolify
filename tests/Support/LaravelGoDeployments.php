<?php

namespace Tests\Support;

/**
 * The parts of a deployment that differ between two runs.
 */
final class LaravelGoDeployments
{
    /**
     * @param  array<string, mixed>  $result
     * @return array<string, mixed>
     */
    public static function normalize(array $result): array
    {
        // An intended difference: Go checks the build paths of a preview that can come from a fork.
        $isPathCheck = fn (string $command): bool => str_contains($command, 'found=inside');
        $result['outside']['ssh'] = array_values(array_filter($result['outside']['ssh'], fn (array $call): bool => ! $isPathCheck($call['stdin'] ?? '')));
        foreach (['added', 'changed'] as $change) {
            foreach ($result['rows']['application_deployment_queues'][$change] ?? [] as $id => $row) {
                $current = &$result['rows']['application_deployment_queues'][$change][$id];
                // An intended difference: Go stores a hash of the preview variables that reach the build.
                if (isset($row['configuration_snapshot'])) {
                    $change === 'added' ? $stored = &$current['configuration_snapshot'] : $stored = &$current['configuration_snapshot'][1];
                    unset($stored['encrypted']['preview_build_hash'], $stored);
                }
                if (isset($row['current_process_id'])) {
                    $current['current_process_id'] = '<process>';
                }
                $logs = $change === 'added' ? $row['logs'] : ($row['logs'][1] ?? null);
                if (! is_array($logs)) {
                    continue;
                }
                $checks = array_unique(array_column(array_filter($logs, fn (array $entry): bool => $isPathCheck($entry['command'] ?? '')), 'batch'));
                // An intended difference: PHP logs the class names of its exceptions, and Go does not.
                $logs = array_values(array_filter($logs, fn (array $entry): bool => ! $isPathCheck($entry['command'] ?? '') && ! str_starts_with($entry['output'], 'Error type: ')));
                foreach ($logs as $index => &$entry) {
                    $entry['order'] = $index + 1;
                    $entry['batch'] -= count(array_filter($checks, fn (int $batch): bool => $batch < $entry['batch']));
                    // PHP logs the file and line of its exception.
                    $entry['output'] = preg_replace('/^(Location:|at) .*$/', '$1 <code>', $entry['output']);
                    $entry['output'] = preg_replace(['/ failed \(\\\\?[\w\\\\]+\): /', '/(^\s*|: )(?:\w+\\\\)*(?:\w+Exception|TypeError|InvalidArgument): /'], [' failed: ', '$1'], $entry['output']);
                }
                unset($entry);
                $change === 'added' ? $current['logs'] = $logs : $current['logs'][1] = $logs;
                unset($current);
            }
        }

        // PHP loses the installation token when it stores the job in the queue, so it can request a second one.
        $tokens = 0;
        $result['outside']['http'] = array_values(array_filter($result['outside']['http'], function (array $request) use (&$tokens): bool {
            return ! str_ends_with($request['url'], '/access_tokens') || $tokens++ === 0;
        }));

        return $result;
    }
}

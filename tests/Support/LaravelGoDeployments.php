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
        foreach (['added', 'changed'] as $change) {
            foreach ($result['rows']['application_deployment_queues'][$change] ?? [] as $id => $row) {
                $current = &$result['rows']['application_deployment_queues'][$change][$id];
                if (isset($row['current_process_id'])) {
                    $current['current_process_id'] = '<process>';
                }
                $logs = $change === 'added' ? $row['logs'] : ($row['logs'][1] ?? null);
                if (! is_array($logs)) {
                    continue;
                }
                foreach ($logs as &$entry) {
                    // PHP logs the file and line of its exception.
                    $entry['output'] = preg_replace('/^(Location:|at) .*$/', '$1 <code>', $entry['output']);
                }
                unset($entry);
                $change === 'added' ? $current['logs'] = $logs : $current['logs'][1] = $logs;
                unset($current);
            }
        }

        return $result;
    }
}
